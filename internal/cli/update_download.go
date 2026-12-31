package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"time"

	"remoteagent/internal/version"
)

const (
	updateChunk   = 512 << 10
	updateWorkers = 6
)

var errRangeUnsupported = errors.New("服务器不支持分段下载")

// Independent connections avoid multiplexing all segments on one slow TCP
// stream. No global transport settings are changed.
func downloadUpdate(ctx context.Context, client *http.Client, url string, size int64, report func(int64, int64)) ([]byte, error) {
	if size <= 0 || size > updateLimit {
		return nil, errors.New("更新包大小无效")
	}
	buf := make([]byte, size)
	var mu sync.Mutex
	var received int64
	if report != nil {
		report(0, size)
	}
	// A segment owns a disjoint byte slice. Short responses resume at the
	// first missing byte. Only unique bytes count towards global progress.
	fetch := func(client *http.Client, parent context.Context, begin, end int64, ranged bool) error {
		pos := begin
		attempt := func() error {
			requestCtx := parent
			if ranged {
				part, cancel := context.WithTimeout(parent, 45*time.Second)
				defer cancel()
				requestCtx = part
			}
			req, err := http.NewRequestWithContext(requestCtx, http.MethodGet, url, nil)
			if err != nil {
				return err
			}
			req.Header.Set("User-Agent", "RemoteAgent/"+version.Current)
			req.Header.Set("Accept-Encoding", "identity")
			if ranged {
				req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", pos, end-1))
			}
			resp, err := client.Do(req)
			if err != nil {
				return err
			}
			defer resp.Body.Close()
			if ranged && resp.StatusCode == http.StatusOK {
				return errRangeUnsupported
			}
			if ranged {
				if resp.StatusCode != 206 || resp.Header.Get("Content-Range") != fmt.Sprintf("bytes %d-%d/%d", pos, end-1, size) {
					return fmt.Errorf("分段响应错误 HTTP %d", resp.StatusCode)
				}
			} else if resp.StatusCode != 200 {
				return fmt.Errorf("下载失败 HTTP %d", resp.StatusCode)
			}
			if resp.ContentLength >= 0 && resp.ContentLength != end-pos {
				return errors.New("响应长度不符")
			}
			for pos < end {
				n, err := resp.Body.Read(buf[pos:min(end, pos+64*1024)])
				pos += int64(n)
				if report != nil && n > 0 {
					mu.Lock()
					if ranged {
						received += int64(n)
					} else {
						received = max(received, pos)
					}
					report(received, size)
					mu.Unlock()
				}
				if err != nil && pos < end {
					return fmt.Errorf("分段下载中断: %w", err)
				}
				if n == 0 && pos < end {
					return io.ErrNoProgress
				}
			}
			return nil
		}
		for i := 0; ; i++ {
			err := attempt()
			if err == nil || !ranged || i == 2 || errors.Is(err, errRangeUnsupported) {
				return err
			}
			select {
			case <-parent.Done():
				return parent.Err()
			case <-time.After(time.Duration(i+1) * 250 * time.Millisecond):
			}
		}
	}
	if size > updateChunk {
		work, cancel := context.WithCancelCause(ctx)
		defer cancel(nil)
		var group sync.WaitGroup
		var next int64
		for range min(int64(updateWorkers), (size+updateChunk-1)/updateChunk) {
			group.Go(func() {
				worker := *client
				base := worker.Transport
				if base == nil {
					base = http.DefaultTransport
				}
				if tr, ok := base.(*http.Transport); ok {
					dedicated := tr.Clone()
					worker.Transport = dedicated
					defer dedicated.CloseIdleConnections()
				}
				for work.Err() == nil {
					mu.Lock()
					begin := next
					next += updateChunk
					mu.Unlock()
					if begin >= size {
						return
					}
					if err := fetch(&worker, work, begin, min(size, begin+updateChunk), true); err != nil {
						cancel(err)
						return
					}
				}
			})
		}
		group.Wait()
		err := context.Cause(work)
		if err == nil {
			return buf, nil
		}
		if !errors.Is(err, errRangeUnsupported) {
			return nil, err
		}
	}
	// A non-range server receives a single full request after all workers stop.
	if err := fetch(client, ctx, 0, size, false); err != nil {
		return nil, err
	}
	return buf, nil
}

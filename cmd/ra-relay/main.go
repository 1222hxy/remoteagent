package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"time"

	"remoteagent/internal/relay"
	"remoteagent/internal/version"
)

const help = `ra-relay 让主控机和目标机分别主动连接同一个 HTTPS 入口。

用法
  ra-relay serve [--listen 127.0.0.1:9845] [--cert FILE --key FILE]

选项
  --listen  默认 127.0.0.1:9845。仅 127.0.0.1 和 [::1] 可省略证书和私钥。
  --cert    入口 TLS 证书链文件（PEM）。
  --key     入口 TLS 私钥文件（PEM）。

使用配对服务时设置 RA_TICKET_KEY 和 RA_AUTH_ORIGIN，接受按设备对和角色签发的中转凭据。
传统模式使用以下环境变量
  RA_RELAY_TOKEN   客户端请求入口时使用的 Bearer 令牌。
  RA_HOST_TOKEN    双端主动连接时由目标机提供的 Bearer 令牌。
  两者必须不同，每个 32 到 4096 字节，只设置令牌本身，不带 Bearer 前缀。

仅接受 POST /v2/link，不接受查询参数、协议升级或压缩。
双端模式只匹配同时在线的设备，不保存离线请求。
`

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "ra-relay", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 1 && (args[0] == "--version" || args[0] == "version") {
		fmt.Println("ra-relay version", version.Current)
		return nil
	}
	if len(args) == 0 || args[0] == "help" || args[0] == "--help" || args[0] == "-h" {
		fmt.Print(help)
		return nil
	}
	if args[0] != "serve" {
		return errors.New("未知命令，请使用 ra-relay --help 查看用法")
	}
	flags := flag.NewFlagSet("serve", flag.ContinueOnError)
	flags.SetOutput(io.Discard) // Never echo unrecognized arguments.
	listen := flags.String("listen", "127.0.0.1:9845", "")
	cert := flags.String("cert", "", "")
	key := flags.String("key", "", "")
	if err := flags.Parse(args[1:]); errors.Is(err, flag.ErrHelp) {
		fmt.Print(help)
		return nil
	} else if err != nil || flags.NArg() != 0 {
		return errors.New("参数无效，请使用 ra-relay serve --help 查看用法")
	}
	host, port, err := net.SplitHostPort(*listen)
	if err != nil || port == "" {
		return errors.New("--listen 需要主机地址和端口")
	}
	if (*cert == "") != (*key == "") || (*cert == "" && host != "127.0.0.1" && host != "::1") {
		return errors.New("非回环监听须使用 TLS，--cert 和 --key 必须同时提供")
	}
	var handler *relay.Pairs
	if signing, ok := os.LookupEnv("RA_TICKET_KEY"); ok {
		handler, err = relay.NewScopedPairs(signing)
		if err == nil {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			err = handler.SyncRooms(ctx, os.Getenv("RA_AUTH_ORIGIN"))
		}
	} else {
		handler, err = relay.NewPairs(os.Getenv("RA_RELAY_TOKEN"), os.Getenv("RA_HOST_TOKEN"))
	}
	if err != nil {
		return err
	}
	defer handler.Close()
	srv := &http.Server{
		Addr:              *listen,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    16 << 10,
		ErrorLog:          log.New(io.Discard, "", 0),
	}
	if *cert != "" {
		return srv.ListenAndServeTLS(*cert, *key)
	}
	return srv.ListenAndServe()
}

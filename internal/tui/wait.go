package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/x/ansi"
	"remoteagent/internal/cloud"
)

type waitPage struct {
	Language
	host                 bool
	owner, value, status string
	remaining            int
	width                int
	deadline             time.Time
	done                 <-chan struct{}
	cancelled            bool
}
type waitFinished struct{}
type secondTick time.Time

func waitTick() tea.Cmd {
	return tea.Tick(time.Second, func(t time.Time) tea.Msg { return secondTick(t) })
}
func (m *waitPage) Init() tea.Cmd {
	await := func() tea.Msg { <-m.done; return waitFinished{} }
	if m.host {
		return tea.Batch(await, waitTick())
	}
	return await
}
func (m *waitPage) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch v := msg.(type) {
	case tea.WindowSizeMsg:
		m.width = max(2, v.Width)
	case secondTick:
		m.remaining = max(0, int(m.deadline.Sub(time.Time(v)).Seconds()))
		return m, waitTick()
	case waitFinished:
		return m, tea.Quit
	case tea.KeyMsg:
		switch v.String() {
		case "esc", "ctrl+c", "q", "Q":
			m.cancelled = true
			return m, tea.Quit
		}
	}
	return m, nil
}
func (m *waitPage) View() string {
	t := m.Text
	width := max(1, min(76, m.width-1))
	rule := muted.Render(strings.Repeat(t("─", "-"), width))
	var rows []string
	if m.status != "" {
		rows = []string{accent.Render(" " + m.status)}
	} else if m.host {
		rows = []string{
			accent.Render(t(" 被控端    等待主控连接", " Host    Waiting for a controller")) + "    " + m.owner, rule, "",
			t(" 在另一个窗口按 1，选择「本机测试」。", " In another window press 1 and select Local test."),
			t(" 从另一台电脑连接时，按 1 选择上方设备名。", " From another computer press 1 and select the device above."), "",
			t(" 也可以手动输入连接码    ", " Or enter this host code    ") + selected.Render(m.value),
			fmt.Sprintf(t(" 剩余 %02d:%02d    连接码只能用于本次请求", " %02d:%02d remaining    Single-use code"), m.remaining/60, m.remaining%60),
		}
	} else {
		rows = []string{
			accent.Render(t(" 主控端    等待被控端确认", " Controller    Waiting for host approval")), rule, "",
			t(" 校验串    ", " Check    ") + selected.Render(m.value), "",
			t(" 请切换到被控窗口，核对这串字符。", " Switch to the host and compare the check above."),
			t(" 两边一致后，在被控窗口按 2 允许连接。", " If they match, press 2 in the host window to approve."),
		}
	}
	rows = append(rows, "", rule, muted.Render(t(" Esc / Ctrl+C 取消并返回", " Esc / Ctrl+C to cancel and go back")))
	for i, line := range rows {
		rows[i] = ansi.Hardwrap(line, width, true)
	}
	return strings.Join(rows, "\n")
}

func (w wizard) progress(label string, fn func(context.Context) error) error {
	return w.monitor(w.ctx, &waitPage{Language: w.Language, status: label, width: 80}, fn)
}

func (w wizard) waitScreen(host bool, owner string) cloud.WaitScreen {
	return func(ctx context.Context, value string, poll func(context.Context) error) error {
		deadline, _ := ctx.Deadline()
		m := &waitPage{Language: w.Language, host: host, owner: owner, value: value, width: 80, deadline: deadline, remaining: max(0, int(time.Until(deadline).Seconds()))}
		return w.monitor(ctx, m, poll)
	}
}

func (w wizard) monitor(ctx context.Context, m *waitPage, poll func(context.Context) error) error {
	if w.simple {
		fmt.Println(plain(m.View()))
	}
	child, cancel := context.WithCancel(ctx)
	defer cancel()
	done := make(chan struct{})
	m.done = done
	var pollError error
	go func() { defer close(done); pollError = poll(child) }()
	err := runPage(ctx, m, w.simple)
	cancel()
	<-done
	switch {
	case m.cancelled:
		return errors.New(w.Text("已取消连接。", "Connection cancelled."))
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return errors.New(w.Text("等待超时。请在被控端重新选择自动连接。", "Timed out. Restart Auto-connect on the host."))
	case err != nil:
		return err
	default:
		return pollError
	}
}

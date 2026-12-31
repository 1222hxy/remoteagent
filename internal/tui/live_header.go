package tui

import (
	"fmt"
	"runtime"
	"strings"
	"time"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/charmbracelet/x/ansi"
	"github.com/shirou/gopsutil/v4/cpu"
	"github.com/shirou/gopsutil/v4/mem"

	"remoteagent/internal/version"
)

const (
	liveBG  = "#101114"
	cardBG  = "#191B20"
	focusBG = "#252934"
)

func ink(hex string) lipgloss.Style { return lipgloss.NewStyle().Foreground(lipgloss.Color(hex)) }

var (
	liveAccent    = ink("#E78A65").Bold(true)
	liveGreen     = ink("#A6DA95")
	liveInfo      = ink("#8AADF4")
	liveGold      = ink("#EED49F")
	liveRed       = ink("#ED8796")
	liveMuted     = ink("#9399B2")
	liveTextStyle = ink("#DCE1ED")
	liveDim       = ink("#52586A")
)

func shade(s lipgloss.Style, bg string) lipgloss.Style { return s.Background(lipgloss.Color(bg)) }

type usageSample struct{ cpu, mem float64 }

func readUsage() tea.Msg {
	u := usageSample{-1, -1}
	if p, err := cpu.Percent(180*time.Millisecond, false); err == nil && len(p) > 0 {
		u.cpu = p[0]
	}
	if v, err := mem.VirtualMemory(); err == nil {
		u.mem = v.UsedPercent
	}
	return u
}
func (m *livePanel) spinner() string {
	frames := []rune(m.Text("·✢✳✶✻✽✻✶✳✢", "|/-\\"))
	return string(frames[(m.now.UnixMilli()/120)%int64(len(frames))])
}
func (m *livePanel) busy(start time.Time) string {
	sec := max(0, int(m.now.Sub(start).Seconds()))
	words := [...]string{"Cooking", "Working", "Brewing", "Thinking", "Processing"}
	return fmt.Sprintf("%s %s%s  %ds", m.spinner(), words[sec/4%len(words)], m.Text("…", "..."), sec)
}

func (m *livePanel) meter(label string, value float64, bars int) string {
	color := liveInfo
	if value >= 90 {
		color = liveRed
	} else if value >= 75 {
		color = liveGold
	}
	pct := " --%"
	if value >= 0 {
		pct = fmt.Sprintf("%3.0f%%", value)
	}
	active := max(0, min(bars, int(value*float64(bars)/100+0.5)))
	return shade(liveMuted, cardBG).Render(label+" ") + shade(color, cardBG).Render(strings.Repeat(m.Text("━", "#"), active)) +
		shade(liveDim, cardBG).Render(strings.Repeat(m.Text("─", "-"), bars-active)) + shade(liveTextStyle, cardBG).Render(pct)
}

func (m *livePanel) header(width int, framed, roomy bool, maxRows int) []string {
	w := width
	if framed {
		w -= 4
		maxRows-- // bottom border
	}
	if roomy {
		maxRows -= 2
	}
	t := m.Text
	state := oneLine(m.state)
	color := liveGold
	if m.online {
		color = liveGreen
	}
	arch := runtime.GOARCH
	if arch == "amd64" {
		arch = "x64"
	}
	osName := map[string]string{"windows": "Windows", "linux": "Linux"}[runtime.GOOS]
	if osName == "" {
		osName = runtime.GOOS
	}
	brand := shade(liveAccent, cardBG).Render(t(" ✻ RemoteAgent ", " * RemoteAgent ")) + shade(liveMuted, cardBG).Render("v"+version.Current)
	if m.updates != nil && w >= 64 && m.updates.state().installed {
		brand += shade(liveGreen, cardBG).Render(t("  ·  重启生效", "  /  Restart to update"))
	} else if m.updates != nil && w >= 64 && m.updates.state().available {
		brand += shade(liveGold, cardBG).Render(t("  ·  有新版本", "  /  Update available"))
	} else if w >= 64 {
		brand += shade(liveTextStyle, cardBG).Render(t("  ·  ChatGPT MCP", "  /  ChatGPT MCP"))
	}
	indicator := shade(color, cardBG).Render(t("● ", "* ") + state + " ")
	since := max(0, int(m.now.Sub(m.start).Seconds()))
	if m.online && w >= 41 {
		indicator += shade(liveTextStyle, cardBG).Render(fmt.Sprintf(" %02d:%02d:%02d ", since/3600, since/60%60, since%60))
	}
	if !m.online && ansi.StringWidth(indicator) > w-25 {
		indicator = shade(color, cardBG).Render(t("● 正在重连 ", "* Reconnecting "))
	}
	id := shade(liveInfo.Bold(true), cardBG).Render(" "+m.name) + shade(liveMuted, cardBG).Render("  "+t("完全控制", "Full control"))
	platform := shade(liveTextStyle, cardBG).Render(osName + " / " + arch + " ")
	warning := !m.online && ansi.StringWidth(state) > w-28
	var address []string
	if !m.hide && !m.urlHidden && m.url != "" {
		url := oneLine(m.url)
		link := shade(liveInfo, cardBG)
		if ansi.StringWidth(id)+ansi.StringWidth(platform)+ansi.StringWidth(url)+6 <= w {
			platform = link.Render(url+"   ") + platform
		} else {
			available := max(1, maxRows-3) // brand, device, metrics
			if warning && available > 1 {
				available--
			}
			if ansi.StringWidth(url)+6 <= w {
				url = " MCP  " + url
			}
			parts := strings.Split(ansi.Hardwrap(url, w, true), "\n")
			if len(parts) > available {
				parts = parts[:available]
				parts[available-1] = ansi.Truncate(parts[available-1]+"...", w, "...")
			}
			for _, part := range parts {
				address = append(address, link.Render(m.pad(part, w)))
			}
		}
	}
	bars := 0
	if w >= 64 {
		bars = min(24, (w-41)/2)
	}
	rtt := "--"
	if m.online && m.latency != nil {
		if d := m.latency(); d > 0 {
			rtt = fmt.Sprintf("%dms", max(1, d.Round(time.Millisecond).Milliseconds()))
		}
	}
	gap := "   "
	if w >= 96 {
		gap = "        "
	}
	usage := m.meter(" CPU", m.usage.cpu, bars) + shade(liveMuted, cardBG).Render(gap) + m.meter(t("内存", "MEM"), m.usage.mem, bars)
	ping := shade(liveMuted, cardBG).Render(t("延迟 ", "RTT ")) + shade(liveInfo, cardBG).Render(rtt+" ")
	rows := []string{joinLive(brand, indicator, w, cardBG), joinLive(id, platform, w, cardBG)}
	rows = append(rows, address...)
	rows = append(rows, joinLive(usage, ping, w, cardBG))
	if warning && len(rows) < maxRows {
		rows = append(rows, shade(liveGold, cardBG).Render(m.pad(" "+state, w)))
	}
	if framed {
		rows[0] = m.frameTop(width, brand+" ", " "+indicator)
		for i := 1; i < len(rows); i++ {
			rows[i] = m.frameRow(width, rows[i])
		}
		if roomy {
			space := m.frameRow(width, "")
			rows = append([]string{rows[0], space}, rows[1:]...)
			rows = append(rows, space)
		}
		rows = append(rows, m.frameBottom(width))
	}
	return rows
}

func joinLive(left, right string, w int, bg string) string {
	room := max(0, w-ansi.StringWidth(right))
	left = ansi.Truncate(left, room, "...")
	gap := strings.Repeat(" ", max(0, room-ansi.StringWidth(left)))
	return ansi.Truncate(left+shade(liveMuted, bg).Render(gap)+right, w, "")
}

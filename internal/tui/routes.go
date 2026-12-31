package tui

import (
	"strings"

	"remoteagent/internal/config"
	"remoteagent/internal/control"
	"remoteagent/internal/credential"
	p "remoteagent/internal/protocol"
)

func (w wizard) configureRoutes(d config.Device, send sender) string {
	t := w.Text
	var labels []string
	for _, r := range d.Routes {
		labels = append(labels, describeRoute(r))
	}
	mode := d.Mode
	if mode == "" {
		mode = t("默认", "default")
	}
	summary := d.Name + " | " + mode + "\n" + strings.Join(labels, "\n")
	q := control.Command{Device: d.Name, Pin: d.Pin}
	i := w.choose(t("通道设置", "Route settings"), []string{
		t("添加或替换通道", "Add or replace a route"),
		t("恢复自动选路", "Enable automatic routing"),
		t("锁定指定通道", "Lock to a route"),
		t("删除通道", "Remove a route"),
		t("返回", "Back"),
	}, summary)
	switch i {
	case 0:
		r, err := w.controllerRoute()
		if err != nil {
			return err.Error()
		}
		if r.Kind == "" {
			return ""
		}
		if w.choose(t("将替换同类型通道", "Replaces any route of this type"), []string{t("确认", "Confirm"), t("返回", "Back")}, d.Name+"\n"+describeRoute(r)) != 0 {
			return ""
		}
		if r.Relay != "" {
			if err := w.controllerToken(&r, d.Pin); err != nil {
				return err.Error()
			}
		}
		q.Action = "route-set"
		q.Route = r
	case 1:
		q.Action, q.Value = "route-lock", "auto"
	case 2, 3:
		labels = append(labels, t("返回", "Back"))
		n := w.choose(d.Name, labels, "")
		if n < 0 || n >= len(d.Routes) {
			return ""
		}
		q.Action, q.Value = "route-lock", d.Routes[n].Kind
		if i == 3 {
			if len(d.Routes) == 1 || d.Mode == q.Value {
				return t("请保留一条通道，删除前先解除锁定。", "Keep at least one route and unlock it before removal.")
			}
			if w.choose(t("删除此通道？", "Remove this route?"), []string{t("取消", "Cancel"), t("删除", "Remove")}, labels[n]) != 1 {
				return ""
			}
			q.Action = "route-remove"
		}
	default:
		return ""
	}
	res := send(w.ctx, q)
	if res.Error != nil {
		if res.Error.Code != p.Unreachable {
			_ = credential.Remove(w.dir, q.Route.TokenEnv)
		}
		return w.fault(res.Error)
	}
	if q.Action == "route-set" && d.Mode != "" && d.Mode != "auto" && d.Mode != q.Route.Kind {
		return t("通道已保存。请在 /routes 解除原通道锁定。", "Route saved. Unlock the existing route via /routes.")
	}
	return t("已保存。输入 /route 检查各路径。", "Saved. Check paths with /route.")
}

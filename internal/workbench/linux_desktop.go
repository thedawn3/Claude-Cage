package workbench

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os/exec"
	"path"
	"regexp"
	"strings"
	"time"

	"al.essio.dev/pkg/shellescape"
	"github.com/sylvinus/agent-vm/internal/cage"
	"github.com/sylvinus/agent-vm/internal/diagnostics"
	"github.com/sylvinus/agent-vm/internal/usererror"
)

//go:embed linux-desktop.sh
var linuxDesktopScript string

const linuxDesktopSocketPath = "/run/cage-linux-desktop/vnc.sock"

var (
	aptPackageNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9+.-]{0,127}$`)
	linuxAppSlugPattern   = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{0,63}$`)
	desktopEntryIDPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,120}\.desktop$`)
)

type linuxDesktopState struct {
	Installed     bool    `json:"installed"`
	Version       string  `json:"version"`
	Running       bool    `json:"running"`
	Failed        bool    `json:"failed"`
	DisplayScale  float64 `json:"display_scale,omitempty"`
	FailureReason string  `json:"failure_reason,omitempty"`
}

type linuxDesktopAppEntry struct {
	ID         string   `json:"id"`
	Name       string   `json:"name"`
	Comment    string   `json:"comment"`
	Exec       string   `json:"exec"`
	Categories []string `json:"categories,omitempty"`
	Source     string   `json:"source"`
	Slug       string   `json:"slug,omitempty"`
}

type linuxDesktopRecommendedApp struct {
	Package     string `json:"package"`
	Name        string `json:"name"`
	Description string `json:"description"`
	DesktopID   string `json:"desktop_id,omitempty"`
	Installed   bool   `json:"installed"`
}

type linuxDesktopAppsResponse struct {
	Apps        []linuxDesktopAppEntry       `json:"apps"`
	Recommended []linuxDesktopRecommendedApp `json:"recommended"`
}

var defaultLinuxDesktopRecommended = []linuxDesktopRecommendedApp{
	{Package: "firefox-esr", Name: "Firefox ESR", Description: "完整隔离网页浏览器（独立于 Cage 内置浏览器）", DesktopID: "firefox-esr.desktop"},
	{Package: "remmina", Name: "Remmina", Description: "SSH / RDP / VNC 图形化远程运维客户端", DesktopID: "org.remmina.Remmina.desktop"},
	{Package: "wireshark", Name: "Wireshark", Description: "客机内部网络抓包与协议分析工具", DesktopID: "org.wireshark.Wireshark.desktop"},
	{Package: "filezilla", Name: "FileZilla", Description: "SFTP / FTP 图形化文件传输工具", DesktopID: "filezilla.desktop"},
	{Package: "keepassxc", Name: "KeePassXC", Description: "离线加密密码库管理器", DesktopID: "org.keepassxc.KeePassXC.desktop"},
	{Package: "mousepad", Name: "Mousepad", Description: "轻量级图形文本与配置编辑器", DesktopID: "org.xfce.mousepad.desktop"},
	{Package: "synaptic", Name: "Synaptic 新立得", Description: "Debian 图形化软件源包管理器", DesktopID: "synaptic.desktop"},
}

// validAptPackageName 校验 Debian 软件包名称，防止命令注入。
func validAptPackageName(name string) bool {
	return aptPackageNamePattern.MatchString(name)
}

// validAppSlug 校验 AppImage 自定义应用标识。
func validAppSlug(slug string) bool {
	return linuxAppSlugPattern.MatchString(slug)
}

// validDesktopEntryID 校验 .desktop 入口文件名，不允许路径分隔符与穿越。
func validDesktopEntryID(id string) bool {
	return !strings.Contains(id, "..") && desktopEntryIDPattern.MatchString(id)
}

// validInstallSource 校验 .deb / .AppImage 安装来源（仅接受 https:// 链接或绝对路径）。
func validInstallSource(src string) bool {
	if src == "" || len(src) > 2048 {
		return false
	}
	for _, r := range src {
		if r <= 0x20 || r == 0x7f {
			return false
		}
	}
	if strings.HasPrefix(src, "https://") {
		u, err := url.Parse(src)
		return err == nil && u.Scheme == "https" && u.Host != ""
	}
	if !strings.HasPrefix(src, "/") {
		return false
	}
	for _, seg := range strings.Split(src, "/") {
		if seg == ".." {
			return false
		}
	}
	cleaned := path.Clean(src)
	return strings.HasPrefix(cleaned, "/") && cleaned != "/"
}

// linuxDesktopCommand 构造单行安全调用的客机脚本。
func linuxDesktopCommand(args ...string) string {
	quoted := make([]string, len(args))
	for i, arg := range args {
		quoted[i] = shellescape.Quote(arg)
	}
	return linuxDesktopScript + "\nlinux_desktop_main " + strings.Join(quoted, " ") + "\n"
}

// runLinuxDesktopWithMonitor 在网络门禁监控下通过维护通道运行下载安装类任务。
func (s *Server) runLinuxDesktopWithMonitor(script string) error {
	s.mu.Lock()
	allowed := s.toolsNetworkAllowedLocked()
	tls12Compat := s.preferences.InstallTLS12Compat
	s.mu.Unlock()
	if !allowed {
		return errors.New("工作台正在退出，请稍后重试安装")
	}
	monitorContext, stopMonitor := context.WithCancel(s.operationContext())
	done := make(chan struct{})
	go func() {
		defer close(done)
		ticker := time.NewTicker(10 * time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-monitorContext.Done():
				return
			case <-ticker.C:
				s.monitorSafety()
			}
		}
	}()
	defer func() {
		stopMonitor()
		s.mu.Lock()
		if s.monitorCancel != nil {
			s.monitorCancel()
		}
		s.mu.Unlock()
		<-done
	}()
	fullScript := cage.InstallTLS12Prelude(tls12Compat) + script
	return RunMaintenanceScript(s.operationContext(), s.configPath, fullScript, s.jobs.execution(), s.jobs.execution())
}

// runLinuxDesktopCommand 通过普通 SSH 会话在客机中执行控制命令并将输出写入作业日志。
func (s *Server) runLinuxDesktopCommand(label string, timeout time.Duration, args ...string) error {
	ctx, cancel := context.WithTimeout(s.operationContext(), timeout)
	defer cancel()
	cmd := s.sshCommand(ctx, "-T", s.sshTarget(), "--", "/bin/bash -se")
	cmd.Stdin = strings.NewReader(linuxDesktopCommand(args...))
	cmd.Stdout, cmd.Stderr = s.jobs.execution(), s.jobs.execution()
	if err := cmd.Run(); err != nil {
		return executionFailure(label, errors.Join(ctx.Err(), err), s.jobs.snapshot().Log)
	}
	return nil
}

// buildStartLinuxDesktopCmd 构造通过标准输入传递解锁密钥并启动 Linux 桌面的 SSH 命令。
func (s *Server) buildStartLinuxDesktopCmd(ctx context.Context, key []byte) *exec.Cmd {
	command := "exec /bin/bash -c " + shellescape.Quote(linuxDesktopScript+"\nlinux_desktop_main \"$@\"\n") + " -- start"
	cmd := s.sshCommand(ctx, "-T", s.sshTarget(), "--", command)
	cmd.Stdin = bytes.NewReader(key)
	cmd.Stdout, cmd.Stderr = s.jobs.execution(), s.jobs.execution()
	return cmd
}

// startLinuxDesktop 获取当前已解锁账号的桌面密钥，并通过标准输入传递给客机启动脚本自动解锁密钥环。
func (s *Server) startLinuxDesktop() error {
	if s.account == nil {
		return errors.New("请先登录 Cage，再启动 Linux 桌面")
	}
	key, err := s.account.desktopKey()
	if err != nil {
		return err
	}
	defer clear(key)
	ctx, cancel := context.WithTimeout(s.operationContext(), 60*time.Second)
	defer cancel()
	cmd := s.buildStartLinuxDesktopCmd(ctx, key)
	if err := cmd.Run(); err != nil {
		return executionFailure("启动 Linux 桌面", errors.Join(ctx.Err(), err), s.jobs.snapshot().Log)
	}
	return nil
}

func (s *Server) linuxDesktopStatus(w http.ResponseWriter, r *http.Request) {
	if !s.vmRunning() {
		http.Error(w, "请先启动 Cage 环境", 409)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	b, err := s.guestQuick(ctx, linuxDesktopCommand("status"))
	if err != nil {
		_ = diagnostics.New(s.profile).Record("warn", "linux-desktop", fmt.Sprintf("read state: %v", err))
		http.Error(w, usererror.Wrap("读取 Linux 桌面状态", err, "请确认环境仍在运行；重新连接后再打开。持续失败时导出诊断包。").Error(), 502)
		return
	}
	var state linuxDesktopState
	if json.Unmarshal(b, &state) != nil {
		http.Error(w, "读取 Linux 桌面状态失败：环境返回的状态格式无效。", 502)
		return
	}
	jsonReply(w, state)
}

func (s *Server) linuxDesktopAction(w http.ResponseWriter, r *http.Request) {
	action := r.PathValue("action")
	if action != "install" && action != "start" && action != "stop" {
		http.NotFound(w, r)
		return
	}
	var input struct{}
	if !readJSON(w, r, &input) {
		return
	}
	if !s.vmRunning() {
		http.Error(w, "请先启动 Cage 环境", 409)
		return
	}
	s.launchRequest(w, r, "linux-desktop-"+action, func() error {
		switch action {
		case "install":
			s.setMessage("正在安装 XFCE4 完整 Linux 桌面及应用运行环境，可在操作详情查看进度…")
			return s.runLinuxDesktopWithMonitor(linuxDesktopCommand("install"))
		case "start":
			s.setMessage("正在启动 Linux 桌面…")
			return s.startLinuxDesktop()
		default:
			s.setMessage("正在关闭 Linux 桌面…")
			return s.runLinuxDesktopCommand("关闭 Linux 桌面", 30*time.Second, "stop")
		}
	})
}

func (s *Server) linuxDesktopCredentials(w http.ResponseWriter, r *http.Request) {
	if !s.vmRunning() {
		http.Error(w, "请先启动 Cage 环境", 409)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	b, err := s.guestQuick(ctx, `set -eu
systemctl is-active --quiet cage-linux-desktop.service
password=$(cat /run/cage-linux-desktop/password)
printf '%s\n' "$password"`)
	password := strings.TrimSpace(string(b))
	if err != nil || len(password) != 8 {
		http.Error(w, "Linux 桌面尚未启动", 409)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	jsonReply(w, map[string]any{"password": password, "display_scale": 1.0, "dynamic_scale": false})
}

func (s *Server) linuxDesktopVNC(w http.ResponseWriter, r *http.Request) {
	if !s.vmRunning() {
		http.Error(w, "环境尚未启动", 409)
		return
	}
	s.streamDesktopSocket(w, r, linuxDesktopSocketPath)
}

func (s *Server) linuxDesktopResize(w http.ResponseWriter, r *http.Request) {
	if !s.vmRunning() {
		http.Error(w, "请先启动 Cage 环境", 409)
		return
	}
	var input struct {
		Width  int     `json:"width"`
		Height int     `json:"height"`
		Scale  float64 `json:"scale"`
	}
	if !readJSON(w, r, &input) {
		return
	}
	if input.Width < 320 || input.Height < 240 || input.Width > 8192 || input.Height > 8192 || !validDisplayDensity(input.Scale) {
		http.Error(w, "画面尺寸无效", 400)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 8*time.Second)
	defer cancel()
	if _, err := s.guestQuick(ctx, linuxDesktopResizeScript(input.Width, input.Height)); err != nil {
		http.Error(w, "Linux 桌面画面尺寸未能调整", 502)
		return
	}
	jsonReply(w, map[string]any{"ok": true})
}

// linuxDesktopResizeScript 生成在客机 :79 显示器下动态切换 xrandr 分辨率的脚本。
func linuxDesktopResizeScript(wid, hei int) string {
	return fmt.Sprintf(`set -eu
export DISPLAY=:79 XAUTHORITY=/run/cage-linux-desktop/Xauthority
name=cage-%dx%d
if ! xrandr --query | grep -q " $name "; then
  xrandr --newmode "$name" %.3f %d %d %d %d %d %d %d %d +HSync -VSync
  xrandr --addmode VNC-0 "$name"
fi
xrandr --output VNC-0 --mode "$name"
for old in $(xrandr --query | awk '/^ +cage-/ {print $1}'); do
  if [ "$old" != "$name" ]; then xrandr --delmode VNC-0 "$old"; xrandr --rmmode "$old"; fi
done`, wid, hei, float64((wid+32)*(hei+8)*60)/1000000, wid, wid+8, wid+16, wid+32, hei, hei+1, hei+2, hei+8)
}

func (s *Server) linuxDesktopApps(w http.ResponseWriter, r *http.Request) {
	if !s.vmRunning() {
		http.Error(w, "请先启动 Cage 环境", 409)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	b, err := s.guestQuick(ctx, linuxDesktopCommand("list-apps"))
	if err != nil {
		http.Error(w, usererror.Wrap("读取桌面应用列表", err, "请确认环境仍在运行。").Error(), 502)
		return
	}
	var raw struct {
		Apps              []linuxDesktopAppEntry `json:"apps"`
		InstalledPackages []string               `json:"installed_packages"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		http.Error(w, "桌面应用列表格式无效", 502)
		return
	}
	installedSet := make(map[string]bool, len(raw.InstalledPackages))
	for _, pkg := range raw.InstalledPackages {
		installedSet[pkg] = true
	}
	recommended := make([]linuxDesktopRecommendedApp, len(defaultLinuxDesktopRecommended))
	for i, item := range defaultLinuxDesktopRecommended {
		item.Installed = installedSet[item.Package]
		recommended[i] = item
	}
	if raw.Apps == nil {
		raw.Apps = []linuxDesktopAppEntry{}
	}
	jsonReply(w, linuxDesktopAppsResponse{
		Apps:        raw.Apps,
		Recommended: recommended,
	})
}

func (s *Server) linuxDesktopInstallApp(w http.ResponseWriter, r *http.Request) {
	if !s.vmRunning() {
		http.Error(w, "请先启动 Cage 环境", 409)
		return
	}
	var input struct {
		Kind     string   `json:"kind"`
		Packages []string `json:"packages"`
		Source   string   `json:"source"`
		Name     string   `json:"name"`
	}
	if !readJSON(w, r, &input) {
		return
	}
	var cmdArgs []string
	var jobMessage string
	switch input.Kind {
	case "apt":
		if len(input.Packages) == 0 || len(input.Packages) > 24 {
			http.Error(w, "请提供 1 到 24 个有效的软件包名称", 400)
			return
		}
		cleaned := make([]string, 0, len(input.Packages))
		for _, p := range input.Packages {
			pkg := strings.TrimSpace(p)
			if !validAptPackageName(pkg) {
				http.Error(w, "软件包名称格式无效："+pkg, 400)
				return
			}
			cleaned = append(cleaned, pkg)
		}
		cmdArgs = append([]string{"install-app", "apt"}, cleaned...)
		jobMessage = "正在通过 APT 安装应用：" + strings.Join(cleaned, " ")
	case "deb":
		src := strings.TrimSpace(input.Source)
		if !validInstallSource(src) {
			http.Error(w, "请输入有效的 .deb 文件绝对路径或 https:// 下载地址", 400)
			return
		}
		cmdArgs = []string{"install-app", "deb", src}
		jobMessage = "正在下载并安装 .deb 桌面应用…"
	case "appimage":
		slug := strings.TrimSpace(input.Name)
		src := strings.TrimSpace(input.Source)
		if !validAppSlug(slug) {
			http.Error(w, "应用标识仅允许小写字母、数字、连字符和下划线", 400)
			return
		}
		if !validInstallSource(src) {
			http.Error(w, "请输入有效的 .AppImage 文件绝对路径或 https:// 下载地址", 400)
			return
		}
		cmdArgs = []string{"install-app", "appimage", slug, src}
		jobMessage = "正在安装 AppImage 应用：" + slug
	default:
		http.Error(w, "不支持的安装方式，请选用 apt、deb 或 appimage", 400)
		return
	}

	s.launchRequest(w, r, "linux-desktop-app-install", func() error {
		s.setMessage(jobMessage)
		return s.runLinuxDesktopWithMonitor(linuxDesktopCommand(cmdArgs...))
	})
}

func (s *Server) linuxDesktopUninstallApp(w http.ResponseWriter, r *http.Request) {
	if !s.vmRunning() {
		http.Error(w, "请先启动 Cage 环境", 409)
		return
	}
	var input struct {
		Kind   string `json:"kind"`
		Target string `json:"target"`
	}
	if !readJSON(w, r, &input) {
		return
	}
	target := strings.TrimSpace(input.Target)
	switch input.Kind {
	case "apt":
		if !validAptPackageName(target) {
			http.Error(w, "软件包名称格式无效", 400)
			return
		}
	case "appimage":
		if !validAppSlug(target) {
			http.Error(w, "AppImage 应用标识无效", 400)
			return
		}
	default:
		http.Error(w, "不支持的卸载方式，请选用 apt 或 appimage", 400)
		return
	}
	s.launchRequest(w, r, "linux-desktop-app-uninstall", func() error {
		s.setMessage("正在卸载应用：" + target)
		return s.runLinuxDesktopCommand("卸载桌面应用", 3*time.Minute, "uninstall-app", input.Kind, target)
	})
}

func (s *Server) linuxDesktopLaunchApp(w http.ResponseWriter, r *http.Request) {
	if !s.vmRunning() {
		http.Error(w, "请先启动 Cage 环境", 409)
		return
	}
	var input struct {
		DesktopID string `json:"desktop_id"`
	}
	if !readJSON(w, r, &input) {
		return
	}
	id := strings.TrimSpace(input.DesktopID)
	if !validDesktopEntryID(id) {
		http.Error(w, "无效的桌面应用入口标识", 400)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	if _, err := s.guestQuick(ctx, linuxDesktopCommand("launch-app", id)); err != nil {
		http.Error(w, usererror.Wrap("启动桌面应用", err, "请确认 Linux 桌面已启动且该应用存在。").Error(), 502)
		return
	}
	jsonReply(w, map[string]any{"ok": true})
}

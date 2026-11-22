package workbench

import (
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/sylvinus/agent-vm/internal/cage"
)

func enableMockRunningVM(t *testing.T, s *Server) {
	t.Helper()
	instanceDir := filepath.Join(s.profile, "state", "lima", cage.InstanceName(s.profile, s.environmentDir()))
	if err := os.MkdirAll(instanceDir, 0o755); err != nil {
		t.Fatal(err)
	}
	payload := fmt.Sprintf(`{"pid":%d}`, os.Getpid())
	if err := os.WriteFile(filepath.Join(instanceDir, "cage-running.json"), []byte(payload), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestLinuxDesktopValidationAndRoutes(t *testing.T) {
	s := testServer(t)

	// 未启动 VM 时，状态与操作接口均应返回 409。
	if w := request(s, "GET", "/api/linux-desktop", s.origin, "", true); w.Code != http.StatusConflict {
		t.Fatalf("GET /api/linux-desktop without VM: got %d, want 409", w.Code)
	}
	if w := request(s, "POST", "/api/linux-desktop/start", s.origin, "{}", true); w.Code != http.StatusConflict {
		t.Fatalf("POST /api/linux-desktop/start without VM: got %d, want 409", w.Code)
	}
	if w := request(s, "GET", "/api/linux-desktop/apps", s.origin, "", true); w.Code != http.StatusConflict {
		t.Fatalf("GET /api/linux-desktop/apps without VM: got %d, want 409", w.Code)
	}

	// 写入存活进程 PID 模拟环境运行中，校验参数边界与非法请求拦截。
	enableMockRunningVM(t, s)

	if w := request(s, "POST", "/api/linux-desktop/unknown", s.origin, "{}", true); w.Code != http.StatusNotFound {
		t.Fatalf("unknown action: got %d, want 404", w.Code)
	}
	if w := request(s, "POST", "/api/linux-desktop/resize", s.origin, `{"width":100,"height":100,"scale":1}`, true); w.Code != http.StatusBadRequest {
		t.Fatalf("invalid resize dimensions: got %d, want 400", w.Code)
	}

	// 校验非法软件包名、非法安装源与非法 desktop_id 均被 400 拒绝。
	badInstalls := []string{
		`{"kind":"apt","packages":[]}`,
		`{"kind":"apt","packages":["vim;rm -rf /"]}`,
		`{"kind":"deb","source":"http://insecure.example/a.deb"}`,
		`{"kind":"deb","source":"/tmp/../etc/passwd"}`,
		`{"kind":"appimage","name":"Bad Name!","source":"https://example.com/app.AppImage"}`,
		`{"kind":"unknown"}`,
	}
	for _, body := range badInstalls {
		if w := request(s, "POST", "/api/linux-desktop/apps/install", s.origin, body, true); w.Code != http.StatusBadRequest {
			t.Fatalf("bad install %s: got %d, want 400", body, w.Code)
		}
	}

	badLaunches := []string{
		`{"desktop_id":""}`,
		`{"desktop_id":"../../etc/passwd.desktop"}`,
		`{"desktop_id":"bad;cmd.desktop"}`,
		`{"desktop_id":"not-desktop"}`,
	}
	for _, body := range badLaunches {
		if w := request(s, "POST", "/api/linux-desktop/apps/launch", s.origin, body, true); w.Code != http.StatusBadRequest {
			t.Fatalf("bad launch %s: got %d, want 400", body, w.Code)
		}
	}

	badUninstalls := []string{
		`{"kind":"apt","target":"../bad"}`,
		`{"kind":"appimage","target":"../bad"}`,
		`{"kind":"deb","target":"foo"}`,
	}
	for _, body := range badUninstalls {
		if w := request(s, "POST", "/api/linux-desktop/apps/uninstall", s.origin, body, true); w.Code != http.StatusBadRequest {
			t.Fatalf("bad uninstall %s: got %d, want 400", body, w.Code)
		}
	}
}

func TestLinuxDesktopResizeScriptAndValidators(t *testing.T) {
	script := linuxDesktopResizeScript(1440, 900)
	if !strings.Contains(script, "DISPLAY=:79") || !strings.Contains(script, "cage-1440x900") {
		t.Fatalf("unexpected resize script: %s", script)
	}
	if !validAptPackageName("firefox-esr") || !validAptPackageName("g++") || validAptPackageName("bad;pkg") {
		t.Fatal("validAptPackageName failed")
	}
	if !validInstallSource("https://example.com/a.deb") || !validInstallSource("/home/alex92/a.deb") {
		t.Fatal("validInstallSource rejected valid input")
	}
	if validInstallSource("http://example.com/a.deb") || validInstallSource("/tmp/../etc/a.deb") || validInstallSource("relative.deb") {
		t.Fatal("validInstallSource accepted unsafe input")
	}
}

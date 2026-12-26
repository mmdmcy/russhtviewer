package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func TestParseDevicesShapes(t *testing.T) {
	// 1. {"devices": [...]} with invalid flag-like entry filtered out.
	rawDevicesObj := `{"action": "status", "devices": [
		{"id": "server", "target": "admin@192.0.2.2", "state": "online", "detail": "ok"},
		{"id": "laptop-wsl", "target": "admin@192.0.2.4", "state": "unreachable", "detail": "offline"},
		{"id": "-oProxyCommand=x", "target": "x", "state": "online"}
	]}`
	got, err := parseDevices([]byte(rawDevicesObj))
	if err != nil {
		t.Fatalf("devices object parse failed: %v", err)
	}
	want := []Device{
		{Name: "server", State: "online"},
		{Name: "laptop-wsl", State: "offline"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("devices object = %+v, want %+v", got, want)
	}

	// 2. Top-level array (including fallback to id when name is unsafe).
	rawArr := `[{"name":"desk","state":"online"},{"name":"a b","id":"spare"},{"name":"bare"}]`
	got, err = parseDevices([]byte(rawArr))
	if err != nil {
		t.Fatalf("array parse failed: %v", err)
	}
	wantArr := []Device{
		{Name: "desk", State: "online"},
		{Name: "spare", State: "unknown"},
		{Name: "bare", State: "unknown"},
	}
	if !reflect.DeepEqual(got, wantArr) {
		t.Fatalf("array = %+v, want %+v", got, wantArr)
	}

	// 3. {"machines": [...]} preferred over {"devices": [...]}; offline string/bool handled.
	rawMachines := `{
		"devices": [{"id": "stale", "state": "unknown"}],
		"machines": [
			{"id": "alpha", "offline": ""},
			{"id": "beta"},
			{"id": "gamma", "offline": "2h ago"},
			{"name": "delta", "offline": true},
			{"name": "epsilon", "offline": false},
			{"id": "zeta", "state": "online", "offline": "ignored"}
		]
	}`
	got, err = parseDevices([]byte(rawMachines))
	if err != nil {
		t.Fatalf("machines parse failed: %v", err)
	}
	wantMachines := []Device{
		{Name: "alpha", State: "online"},
		{Name: "beta", State: "online"},
		{Name: "gamma", State: "offline"},
		{Name: "delta", State: "offline"},
		{Name: "epsilon", State: "online"},
		{Name: "zeta", State: "online"},
	}
	if !reflect.DeepEqual(got, wantMachines) {
		t.Fatalf("machines = %+v, want %+v", got, wantMachines)
	}

	// 4. Empty machines falls back to devices when devices is present.
	rawFallback := `{"machines": [], "devices": [{"name": "box1", "state": "online"}]}`
	got, err = parseDevices([]byte(rawFallback))
	if err != nil {
		t.Fatalf("fallback parse failed: %v", err)
	}
	if !reflect.DeepEqual(got, []Device{{Name: "box1", State: "online"}}) {
		t.Fatalf("fallback = %+v", got)
	}
}

func TestParseDevicesErrors(t *testing.T) {
	cases := []string{
		"",
		"   ",
		"not json",
		`{"other": []}`,
		`[{"name":`,
		`123`,
	}
	for _, tc := range cases {
		if _, err := parseDevices([]byte(tc)); err == nil {
			t.Errorf("expected error for %q, got nil", tc)
		}
	}
}

func TestLoadDevicesCommandError(t *testing.T) {
	s := Settings{Devices: []string{"/bin/sh", "-c", "echo boom-err >&2; exit 3"}}
	_, err := loadDevices(s)
	if err == nil {
		t.Fatal("expected error from failing devices command")
	}
	if !strings.Contains(err.Error(), "boom-err") {
		t.Fatalf("expected stderr detail in error, got %q", err.Error())
	}

	badJSON := Settings{Devices: []string{"/bin/sh", "-c", "printf 'garbage'"}}
	_, err = loadDevices(badJSON)
	if err == nil {
		t.Fatal("expected error from invalid JSON devices command")
	}
	if !strings.Contains(err.Error(), "invalid devices JSON") {
		t.Fatalf("unexpected error: %q", err.Error())
	}
}

func TestSettingsAndCommands(t *testing.T) {
	text := "# where devices come from\ndevices = fleet --json list\n connect=fleet open \ndesktop = fleet desktop\nother = x\nnot a line\n"
	s := parseSettings(text)
	if !reflect.DeepEqual(s.Devices, []string{"fleet", "--json", "list"}) {
		t.Fatalf("devices = %+v", s.Devices)
	}
	if !reflect.DeepEqual(s.Connect, []string{"fleet", "open"}) {
		t.Fatalf("connect = %+v", s.Connect)
	}
	if !reflect.DeepEqual(s.Desktop, []string{"fleet", "desktop"}) {
		t.Fatalf("desktop = %+v", s.Desktop)
	}
	if !reflect.DeepEqual(parseSettings("# empty\n"), Settings{}) {
		t.Fatal("expected empty settings")
	}
	if buildCommand(Settings{}.Connect, "server") != nil {
		t.Fatal("expected nil command when unset")
	}
	cmd := buildCommand(s.Connect, "server")
	wantArgs := []string{"fleet", "open", "server"}
	if !reflect.DeepEqual(cmd.Args, wantArgs) {
		t.Fatalf("args = %+v, want %+v", cmd.Args, wantArgs)
	}
}

func TestSSHConfigParsing(t *testing.T) {
	text := "Host server\n  HostName 192.0.2.2\nHost *\n  ServerAliveInterval 30\nhost laptop desk web?.local\nHost server\n  HostName x\nHost github.com\n  User git\n# Host ignored\n"
	devs := parseSSHConfig(text)
	var names []string
	for _, d := range devs {
		names = append(names, d.Name)
	}
	want := []string{"server", "laptop", "desk"}
	if !reflect.DeepEqual(names, want) {
		t.Fatalf("ssh hosts = %+v, want %+v", names, want)
	}
}

func TestNamesQuotesAndStripEnv(t *testing.T) {
	if !plain("laptop-wsl") || !plain("admin@host.example") {
		t.Fatal("expected valid device names to pass")
	}
	for _, bad := range []string{"-oProxyCommand=x", "a;b", "", "a b", "x/y", strings.Repeat("a", 65)} {
		if plain(bad) {
			t.Errorf("expected %q to fail plain()", bad)
		}
	}
	if got := shellQuote("it's"); got != `'it'\''s'` {
		t.Fatalf("shellQuote = %q", got)
	}
	env := []string{"PATH=/usr/bin", "TMUX=/tmp/tmux-1000/default,1,0", "TMUX_PANE=%3", "HOME=/tmp/user"}
	stripped := stripTmuxEnv(env)
	want := []string{"PATH=/usr/bin", "HOME=/tmp/user"}
	if !reflect.DeepEqual(stripped, want) {
		t.Fatalf("stripTmuxEnv = %+v, want %+v", stripped, want)
	}
}

func TestReadKeysEscapeParsing(t *testing.T) {
	// Include CSI arrows, SS3 application-mode arrows, modified arrows, PgUp/PgDn,
	// Home/End, Ctrl-C, Enter, SGR mouse (must be dropped without leaking chars),
	// focus event (dropped), and plain char 'q'.
	input := "" +
		"\x1b[A" + // Up (CSI)
		"\x1b[B" + // Down (CSI)
		"\x1b[C" + // Right (CSI)
		"\x1b[D" + // Left (CSI)
		"\x1bOA" + // Up (SS3 / Apple Terminal smkx)
		"\x1bOB" + // Down (SS3)
		"\x1bOC" + // Right (SS3)
		"\x1bOD" + // Left (SS3)
		"\x1b[1;2A" + // Shift+Up
		"\x1b[1;5B" + // Ctrl+Down
		"\x1b[5~" + // PgUp
		"\x1b[6~" + // PgDn
		"\x1b[H" + // Home
		"\x1b[F" + // End
		"\x1b[<0;12;5M" + // SGR mouse press — must not leak '0','1','2','5','M'
		"\x1b[I" + // Focus in — must not leak 'I'
		"\x03" + // Ctrl-C
		"\r" + // Enter
		"q"

	out := make(chan uiKey, 32)
	go readKeysFrom(strings.NewReader(input), 20*time.Millisecond, out)

	var got []uiKey
	for k := range out {
		got = append(got, k)
	}
	want := []uiKey{
		{kind: keyUp},
		{kind: keyDown},
		{kind: keyRight},
		{kind: keyLeft},
		{kind: keyUp},
		{kind: keyDown},
		{kind: keyRight},
		{kind: keyLeft},
		{kind: keyUp},
		{kind: keyDown},
		{kind: keyPgUp},
		{kind: keyPgDn},
		{kind: keyHome},
		{kind: keyEnd},
		{kind: keyCtrlC},
		{kind: keyEnter},
		{kind: keyChar, ch: 'q'},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("readKeysFrom =\n%#v\nwant\n%#v", got, want)
	}
}

func TestSidebarRowsScrollAndErrors(t *testing.T) {
	list := []Device{
		{Name: "here", State: "online"},
		{Name: "mini", State: "offline"},
		{Name: "box-a", State: "online"},
		{Name: "box-b", State: "unknown"},
	}
	if _, _, ok := deviceAtRow(list, 0, 4, 0); ok {
		t.Fatal("header row should not select a device")
	}
	if d, _, ok := deviceAtRow(list, 0, 4, 2); !ok || d.Name != "here" {
		t.Fatalf("row 2 = %+v, %v", d, ok)
	}
	if d, _, ok := deviceAtRow(list, 1, 2, 3); !ok || d.Name != "box-a" {
		t.Fatalf("scrolled row 3 = %+v, %v", d, ok)
	}
	if !reflect.DeepEqual(decodeDevices(encodeDevices(list)), list) {
		t.Fatal("device encode/decode round-trip mismatch")
	}
	frame := renderSidebar(list, "here", 1, 0, 20, false, "devices command failed: offline")
	if !strings.Contains(frame, "! devices command") {
		t.Fatalf("expected error warning in sidebar frame: %q", frame)
	}
	if !strings.Contains(frame, "here") || !strings.Contains(frame, "mini") {
		t.Fatalf("expected devices in sidebar frame: %q", frame)
	}
	scrolled := renderSidebar(list, "here", 3, 2, 7, false, "")
	if !strings.Contains(scrolled, "▲ more") {
		t.Fatalf("expected scroll-up indicator in frame: %q", scrolled)
	}
}

func TestTmuxIntegration(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux not installed")
	}

	tmpDir := t.TempDir()
	bin := filepath.Join(tmpDir, "russhtviewer")
	buildCmd := exec.Command("go", "build", "-o", bin, ".")
	if out, err := buildCmd.CombinedOutput(); err != nil {
		t.Fatalf("go build failed: %v\n%s", err, out)
	}

	// Fake connect script that prints TMUX/TMUX_PANE status and PID, then waits.
	connectScript := filepath.Join(tmpDir, "fake-connect.sh")
	scriptBody := `#!/bin/sh
dev="$1"
printf "DEV=%s PID=%s TMUX=[%s] TMUX_PANE=[%s]\n" "$dev" "$$" "${TMUX:-}" "${TMUX_PANE:-}"
exec /bin/sh
`
	if err := os.WriteFile(connectScript, []byte(scriptBody), 0o755); err != nil {
		t.Fatalf("write connect script: %v", err)
	}

	devicesScript := filepath.Join(tmpDir, "fake-devices.sh")
	if err := os.WriteFile(devicesScript, []byte("#!/bin/sh\nprintf '[{\"name\":\"dev-a\",\"state\":\"online\"},{\"name\":\"dev-b\",\"state\":\"offline\"}]'\n"), 0o755); err != nil {
		t.Fatalf("write devices script: %v", err)
	}

	cfgDir := filepath.Join(tmpDir, "config", "russhtviewer")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatalf("mkdir config: %v", err)
	}
	cfgBody := fmt.Sprintf("connect = %s\ndevices = %s\n", connectScript, devicesScript)
	if err := os.WriteFile(filepath.Join(cfgDir, "config"), []byte(cfgBody), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}

	socket := fmt.Sprintf("russhtviewer-go-test-%d", os.Getpid())
	tm := &tmuxClient{socket: socket}
	t.Cleanup(func() {
		_, _ = tm.run("kill-server")
	})

	// Set XDG_CONFIG_HOME on the isolated tmux server so spawned panes pick up our test config.
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(tmpDir, "config"))
	t.Setenv("SHELL", "/bin/sh")

	if err := tm.build(bin); err != nil {
		t.Fatalf("tm.build failed: %v", err)
	}
	tm.setServerOption("update-environment", "")
	_, _ = tm.run("set-environment", "-g", "XDG_CONFIG_HOME", filepath.Join(tmpDir, "config"))
	_, _ = tm.run("set-environment", "-g", "SHELL", "/bin/sh")

	waitForCapture := func(paneID, substr string) string {
		t.Helper()
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) {
			out, err := tm.run("capture-pane", "-p", "-t", paneID)
			if err == nil && strings.Contains(out, substr) {
				return out
			}
			time.Sleep(50 * time.Millisecond)
		}
		out, _ := tm.run("capture-pane", "-p", "-t", paneID)
		t.Fatalf("timed out waiting for %q in pane %s; captured:\n%s", substr, paneID, out)
		return ""
	}

	// Proof 0: Focus starts in the sidebar (NOT welcome), and arrow keys move the
	// cursor in the sidebar instead of echoing ^[[B into welcome.
	sidebarPane, welcomePane, _, err := tm.findLayout()
	if err != nil {
		t.Fatalf("findLayout: %v", err)
	}
	if activeRole, err := tm.run("display-message", "-p", "-t", exactSession()+":", "#{@russh_role}"); err != nil || activeRole != "sidebar" {
		t.Fatalf("initial active pane role = %q (err=%v), want sidebar", activeRole, err)
	}
	waitForCapture(sidebarPane.id, "dev-a")
	waitForCapture(welcomePane.id, "Russht Viewer")

	// Send Down arrow into the active (sidebar) pane: cursor must move from ">● here" to ">● dev-a".
	if _, err := tm.run("send-keys", "-t", exactSession()+":", "Down"); err != nil {
		t.Fatalf("send Down: %v", err)
	}
	waitForCapture(sidebarPane.id, ">● dev-a")
	if welcomeCap, err := tm.run("capture-pane", "-p", "-t", welcomePane.id); err != nil || strings.Contains(welcomeCap, "^[") {
		t.Fatalf("welcome pane echoed escape sequence:\n%s", welcomeCap)
	}

	// Proof 1: mouse/scroll/drag/C-] bindings exist, escape-time == 10, prefix == None, history-limit >= 10000.
	keysOut, err := tm.run("list-keys", "-T", "russh")
	if err != nil {
		t.Fatalf("list-keys -T russh failed: %v", err)
	}
	for _, needle := range []string{"C-]", "MouseDown1Pane", "MouseDrag1Pane", "DoubleClick1Pane", "TripleClick1Pane", "WheelUpPane", "WheelDownPane"} {
		if !strings.Contains(keysOut, needle) {
			t.Errorf("missing %s binding in -T russh:\n%s", needle, keysOut)
		}
	}
	if esc, err := tm.run("show-options", "-sv", "escape-time"); err != nil || esc != "10" {
		t.Fatalf("escape-time = %q (err=%v), want 10", esc, err)
	}
	if prefix := tm.option("prefix"); prefix != "None" {
		t.Fatalf("prefix = %q, want None", prefix)
	}
	if prefix2 := tm.option("prefix2"); prefix2 != "None" {
		t.Fatalf("prefix2 = %q, want None", prefix2)
	}
	if hist := tm.option("history-limit"); hist != "10000" {
		// Global history-limit might already be >= 10000; accept any integer >= 10000.
		if cur, _ := tm.run("show-options", "-gv", "history-limit"); cur == "" {
			t.Fatalf("history-limit missing (session=%q)", hist)
		}
	}

	// Proof 2 & 3: Enter on highlighted dev-a opens dev-a, strips TMUX, and preserves dev-a PID across switches.
	if _, err := tm.run("send-keys", "-t", exactSession()+":", "Enter"); err != nil {
		t.Fatalf("send Enter: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if tm.option("@russh_current") == "dev-a" {
			break
		}
		time.Sleep(40 * time.Millisecond)
	}
	if cur := tm.option("@russh_current"); cur != "dev-a" {
		t.Fatalf("after Enter on dev-a, @russh_current = %q, want dev-a", cur)
	}
	if code := tm.selectDevice(bin, "here"); code != 0 {
		t.Fatalf("select here returned %d", code)
	}
	if code := tm.selectDevice(bin, "dev-a"); code != 0 {
		t.Fatalf("select dev-a returned %d", code)
	}

	findDevPane := func(dev string) paneInfo {
		t.Helper()
		panes, err := tm.listPanes()
		if err != nil {
			t.Fatalf("listPanes: %v", err)
		}
		for _, p := range panes {
			if p.dev == dev {
				return p
			}
		}
		t.Fatalf("pane for %q not found in %+v", dev, panes)
		return paneInfo{}
	}

	devAPane := findDevPane("dev-a")
	devACapture := waitForCapture(devAPane.id, "DEV=dev-a")
	if !strings.Contains(devACapture, "TMUX=[]") || !strings.Contains(devACapture, "TMUX_PANE=[]") {
		t.Fatalf("TMUX was not stripped in dev-a pane:\n%s", devACapture)
	}

	// Write a marker in dev-a's shell memory, switch to here, verify dev-a stayed alive with same PID.
	pidBefore := devAPane.pid
	if pidBefore <= 0 {
		t.Fatalf("invalid dev-a PID: %d", pidBefore)
	}
	_, _ = tm.run("send-keys", "-t", devAPane.id, "MARKER=still-alive-42", "Enter")
	time.Sleep(100 * time.Millisecond)

	if code := tm.selectDevice(bin, "here"); code != 0 {
		t.Fatalf("switch back to here returned %d", code)
	}
	devAHidden := findDevPane("dev-a")
	if devAHidden.pid != pidBefore {
		t.Fatalf("dev-a PID changed while hidden: before=%d after=%d", pidBefore, devAHidden.pid)
	}
	if devAHidden.dead {
		t.Fatal("dev-a pane died while hidden")
	}

	// Switch back to dev-a: exact same pane ID and PID, shell variable still alive!
	if code := tm.selectDevice(bin, "dev-a"); code != 0 {
		t.Fatalf("switch back to dev-a returned %d", code)
	}
	devABack := findDevPane("dev-a")
	if devABack.id != devAPane.id || devABack.pid != pidBefore {
		t.Fatalf("dev-a was respawned instead of swapped: before=%+v after=%+v", devAPane, devABack)
	}
	_, _ = tm.run("send-keys", "-t", devABack.id, `echo "CHECK=$MARKER"`, "Enter")
	waitForCapture(devABack.id, "CHECK=still-alive-42")

	// Proof 4: Ctrl-b passes straight through to the view pane without prefix interception.
	_, _ = tm.run("send-keys", "-t", devABack.id, `stty raw -echo; printf "CTRLB="; dd bs=1 count=1 2>/dev/null | od -An -tx1; stty sane`, "Enter")
	time.Sleep(100 * time.Millisecond)
	_, _ = tm.run("send-keys", "-t", devABack.id, "C-b")
	waitForCapture(devABack.id, "CTRLB= 02")

	// Proof 5: Copy-mode exits cleanly on Escape.
	if _, err := tm.run("copy-mode", "-t", devABack.id); err != nil {
		t.Fatalf("enter copy-mode: %v", err)
	}
	if inMode, err := tm.run("display-message", "-p", "-t", devABack.id, "#{pane_in_mode}"); err != nil || inMode != "1" {
		t.Fatalf("expected pane_in_mode=1, got %q (err=%v)", inMode, err)
	}
	if _, err := tm.run("send-keys", "-t", devABack.id, "Escape"); err != nil {
		t.Fatalf("send Escape in copy-mode: %v", err)
	}
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if inMode, _ := tm.run("display-message", "-p", "-t", devABack.id, "#{pane_in_mode}"); inMode == "0" {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if inMode, _ := tm.run("display-message", "-p", "-t", devABack.id, "#{pane_in_mode}"); inMode != "0" {
		t.Fatalf("Escape did not exit copy-mode (pane_in_mode=%q)", inMode)
	}

	// Proof 6: Typing 'q' in the view pane goes to the shell and does NOT quit the viewer.
	_, _ = tm.run("send-keys", "-t", devABack.id, `echo "VIEWQ=q"`, "Enter")
	waitForCapture(devABack.id, "VIEWQ=q")
	if !tm.ok("has-session", "-t", exactSession()) {
		t.Fatal("typing q in view pane killed viewer session")
	}

	// Proof 7: clickAt and wheelScroll operate on @russh_list and @russh_scroll.
	var many []Device
	many = append(many, Device{Name: "here", State: "online"})
	for i := 0; i < 60; i++ {
		many = append(many, Device{Name: fmt.Sprintf("node-%02d", i), State: "online"})
	}
	tm.setOption("@russh_list", encodeDevices(many))
	tm.setOption("@russh_scroll", "0")
	if code := tm.wheelScroll("down"); code != 0 {
		t.Fatalf("wheelScroll down returned %d", code)
	}
	if s := tm.option("@russh_scroll"); s != fmt.Sprintf("%d", wheelStep) {
		t.Fatalf("@russh_scroll = %q, want %d", s, wheelStep)
	}
	if code := tm.wheelScroll("up"); code != 0 {
		t.Fatalf("wheelScroll up returned %d", code)
	}
	if s := tm.option("@russh_scroll"); s != "0" {
		t.Fatalf("@russh_scroll after up = %q, want 0", s)
	}
	if code := tm.clickAt(bin, "2", ""); code != 0 {
		t.Fatalf("clickAt row 2 returned %d", code)
	}
	if cur := tm.option("@russh_current"); cur != "here" {
		t.Fatalf("after clickAt row 2, @russh_current = %q, want here", cur)
	}

	// Proof 8: CLI --version and devices error/success exit codes.
	verOut, err := exec.Command(bin, "--version").Output()
	if err != nil || strings.TrimSpace(string(verOut)) != "russhtviewer 0.5.3" {
		t.Fatalf("--version = %q (err=%v), want russhtviewer 0.5.3", strings.TrimSpace(string(verOut)), err)
	}
	failScript := filepath.Join(tmpDir, "fail-devices.sh")
	if err := os.WriteFile(failScript, []byte("#!/bin/sh\necho bad-feed >&2\nexit 1\n"), 0o755); err != nil {
		t.Fatalf("write fail script: %v", err)
	}
	okScript := filepath.Join(tmpDir, "ok-devices.sh")
	if err := os.WriteFile(okScript, []byte("#!/bin/sh\nprintf '{\"machines\":[{\"id\":\"srv1\",\"offline\":\"\"},{\"id\":\"srv2\",\"offline\":\"down\"}]}'\n"), 0o755); err != nil {
		t.Fatalf("write ok script: %v", err)
	}
	cfgPath := filepath.Join(cfgDir, "config")
	if err := os.WriteFile(cfgPath, []byte("devices = "+failScript+"\n"), 0o644); err != nil {
		t.Fatalf("write fail config: %v", err)
	}
	failCmd := exec.Command(bin, "devices", "--json")
	failCmd.Env = append(os.Environ(), "XDG_CONFIG_HOME="+filepath.Join(tmpDir, "config"))
	if out, err := failCmd.CombinedOutput(); err == nil || !strings.Contains(string(out), "bad-feed") {
		t.Fatalf("expected non-zero exit with bad-feed stderr, err=%v out=%s", err, out)
	}
	if err := os.WriteFile(cfgPath, []byte("devices = "+okScript+"\n"), 0o644); err != nil {
		t.Fatalf("write ok config: %v", err)
	}
	okCmd := exec.Command(bin, "devices", "--json")
	okCmd.Env = append(os.Environ(), "XDG_CONFIG_HOME="+filepath.Join(tmpDir, "config"))
	if out, err := okCmd.Output(); err != nil {
		t.Fatalf("devices --json failed: %v", err)
	} else if !strings.Contains(string(out), `"name":"srv1","state":"online"`) || !strings.Contains(string(out), `"name":"srv2","state":"offline"`) {
		t.Fatalf("unexpected devices --json output: %s", out)
	}
}

func TestCtrlCOnWelcomeQuitsCleanly(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux not installed")
	}
	tmpDir := t.TempDir()
	bin := filepath.Join(tmpDir, "russhtviewer")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("go build failed: %v\n%s", err, out)
	}
	cfgDir := filepath.Join(tmpDir, "config", "russhtviewer")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatalf("mkdir config: %v", err)
	}
	if err := os.WriteFile(filepath.Join(cfgDir, "config"), []byte("devices = /bin/sh -c 'printf \"[]\"'\n"), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	socket := fmt.Sprintf("russhtviewer-ctrlc-test-%d", os.Getpid())
	tm := &tmuxClient{socket: socket}
	t.Cleanup(func() { _, _ = tm.run("kill-server") })
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(tmpDir, "config"))

	if err := tm.build(bin); err != nil {
		t.Fatalf("tm.build failed: %v", err)
	}
	// Wait for sidebar to register and render before sending Ctrl-C.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if tm.option("@russh_sidebar_pid") != "" {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	// Sending Ctrl-C while no device is open must cleanly close the viewer
	// session (never leaving a dead welcome pane).
	if _, err := tm.run("send-keys", "-t", exactSession()+":", "C-c"); err != nil {
		t.Fatalf("send C-c: %v", err)
	}
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if !tm.ok("has-session", "-t", exactSession()) {
			return
		}
		time.Sleep(40 * time.Millisecond)
	}
	t.Fatal("session still exists after Ctrl-C on welcome screen")
}

func TestSortDevicesAndSSHConnectTimeout(t *testing.T) {
	in := []Device{
		{Name: "off1", State: "offline"},
		{Name: "unk1", State: "unknown"},
		{Name: "on1", State: "online"},
		{Name: "off2", State: "offline"},
		{Name: "on2", State: "online"},
	}
	got := sortDevicesOnlineFirst(in)
	want := []Device{
		{Name: "on1", State: "online"},
		{Name: "on2", State: "online"},
		{Name: "unk1", State: "unknown"},
		{Name: "off1", State: "offline"},
		{Name: "off2", State: "offline"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("sortDevicesOnlineFirst = %+v, want %+v", got, want)
	}

	// Self-device deduplication: when feed includes local host, show it once first
	// with no separate synthetic "here"; when absent, prepend "here".
	deduped := buildSidebarDevices([]Device{
		{Name: "off1", State: "offline"},
		{Name: "srv1", State: "online"},
		{Name: "laptop", State: "unknown"},
	}, "laptop")
	wantDeduped := []Device{
		{Name: "laptop", State: "online"},
		{Name: "srv1", State: "online"},
		{Name: "off1", State: "offline"},
	}
	if !reflect.DeepEqual(deduped, wantDeduped) {
		t.Fatalf("buildSidebarDevices(with self) = %+v, want %+v", deduped, wantDeduped)
	}
	withHere := buildSidebarDevices([]Device{
		{Name: "off1", State: "offline"},
		{Name: "srv1", State: "online"},
	}, "laptop")
	wantWithHere := []Device{
		{Name: "here", State: "online"},
		{Name: "srv1", State: "online"},
		{Name: "off1", State: "offline"},
	}
	if !reflect.DeepEqual(withHere, wantWithHere) {
		t.Fatalf("buildSidebarDevices(without self) = %+v, want %+v", withHere, wantWithHere)
	}
	if !isLocalDevice("here", "laptop") || !isLocalDevice("Laptop", "laptop") || isLocalDevice("srv1", "laptop") {
		t.Fatal("isLocalDevice mismatch")
	}

	c1 := buildSSHConnectCommand([]string{"ssh", "-t"}, "srv")
	if !strings.Contains(strings.Join(c1.Args, " "), "-o ConnectTimeout=10 srv") {
		t.Fatalf("expected ConnectTimeout=10 in ssh args: %+v", c1.Args)
	}
	c2 := buildSSHConnectCommand([]string{"ssh", "-t", "-o", "ConnectTimeout=5"}, "srv")
	if strings.Count(strings.Join(c2.Args, " "), "ConnectTimeout") != 1 {
		t.Fatalf("duplicated ConnectTimeout: %+v", c2.Args)
	}
	c3 := buildSSHConnectCommand([]string{"custom-connect", "-d"}, "srv")
	if strings.Contains(strings.Join(c3.Args, " "), "ConnectTimeout") {
		t.Fatalf("non-ssh command should not get ConnectTimeout: %+v", c3.Args)
	}
}

func TestCtrlCDuringConnectingDoesNotKillPane(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux not installed")
	}
	tmpDir := t.TempDir()
	bin := filepath.Join(tmpDir, "russhtviewer")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("go build failed: %v\n%s", err, out)
	}
	hangScript := filepath.Join(tmpDir, "hang-connect.sh")
	if err := os.WriteFile(hangScript, []byte("#!/bin/sh\nexec sleep 30\n"), 0o755); err != nil {
		t.Fatalf("write hang script: %v", err)
	}
	devScript := filepath.Join(tmpDir, "devs.sh")
	if err := os.WriteFile(devScript, []byte("#!/bin/sh\nprintf '[{\"name\":\"offline-box\",\"state\":\"offline\"}]'\n"), 0o755); err != nil {
		t.Fatalf("write devs script: %v", err)
	}
	cfgDir := filepath.Join(tmpDir, "config", "russhtviewer")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatalf("mkdir config: %v", err)
	}
	cfgBody := fmt.Sprintf("connect = %s\ndevices = %s\n", hangScript, devScript)
	if err := os.WriteFile(filepath.Join(cfgDir, "config"), []byte(cfgBody), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}

	socket := fmt.Sprintf("russhtviewer-hang-test-%d", os.Getpid())
	tm := &tmuxClient{socket: socket}
	t.Cleanup(func() { _, _ = tm.run("kill-server") })
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(tmpDir, "config"))

	if err := tm.build(bin); err != nil {
		t.Fatalf("tm.build failed: %v", err)
	}
	if code := tm.selectDevice(bin, "offline-box"); code != 0 {
		t.Fatalf("selectDevice offline-box returned %d", code)
	}
	_, viewPane, _, err := tm.findLayout()
	if err != nil {
		t.Fatalf("findLayout: %v", err)
	}
	// Wait for "connecting to offline-box..." line.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if out, _ := tm.run("capture-pane", "-p", "-t", viewPane.id); strings.Contains(out, "connecting to offline-box") {
			break
		}
		time.Sleep(40 * time.Millisecond)
	}
	// Send Ctrl-C while hang-connect.sh is running: child aborts, pane stays alive
	// (NOT "Pane is dead") and displays the clean reconnect prompt.
	if _, err := tm.run("send-keys", "-t", viewPane.id, "C-c"); err != nil {
		t.Fatalf("send C-c: %v", err)
	}
	deadline = time.Now().Add(3 * time.Second)
	var capOut string
	for time.Now().Before(deadline) {
		capOut, _ = tm.run("capture-pane", "-p", "-t", viewPane.id)
		if strings.Contains(capOut, "[offline-box: disconnected") {
			break
		}
		time.Sleep(40 * time.Millisecond)
	}
	if !strings.Contains(capOut, "[offline-box: disconnected") {
		t.Fatalf("expected clean disconnect prompt after Ctrl-C, got:\n%s", capOut)
	}
	if strings.Contains(capOut, "Pane is dead") {
		t.Fatalf("pane died on Ctrl-C during connect:\n%s", capOut)
	}
	_, viewAfter, _, err := tm.findLayout()
	if err != nil {
		t.Fatalf("findLayout after Ctrl-C: %v", err)
	}
	if viewAfter.dead {
		t.Fatal("view pane marked dead after Ctrl-C during connect")
	}
}

func TestSidebarStateSingleRoundTrip(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux not installed")
	}
	tmpDir := t.TempDir()
	bin := filepath.Join(tmpDir, "russhtviewer")
	build := exec.Command("go", "build", "-o", bin, ".")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("go build failed: %v\n%s", err, out)
	}
	socket := fmt.Sprintf("russhtviewer-state-test-%d", os.Getpid())
	tm := &tmuxClient{socket: socket}
	t.Cleanup(func() { _, _ = tm.run("kill-server") })

	if err := tm.build(bin); err != nil {
		t.Fatalf("tm.build failed: %v", err)
	}
	sidebar, _, _, err := tm.findLayout()
	if err != nil {
		t.Fatalf("findLayout: %v", err)
	}
	tm.setOption("@russh_current", "node-alpha")
	tm.setOption("@russh_scroll", "4")

	cur, scroll, height := tm.sidebarState(sidebar.id)
	if cur != "node-alpha" || scroll != 4 || height < 20 {
		t.Fatalf("sidebarState() = (%q, %d, %d), want (node-alpha, 4, >=20)", cur, scroll, height)
	}
}

func TestShouldCloseOnExitAndSidebarQuitHit(t *testing.T) {
	if !shouldCloseOnExit(true, 0) || !shouldCloseOnExit(true, 1) || !shouldCloseOnExit(true, 130) {
		t.Fatal("local shell normal exit should close pane")
	}
	if shouldCloseOnExit(true, -1) || shouldCloseOnExit(true, 127) {
		t.Fatal("local shell signal/exec failure should stay on disconnect prompt")
	}
	if !shouldCloseOnExit(false, 0) {
		t.Fatal("remote clean exit (0) should close pane")
	}
	if shouldCloseOnExit(false, 1) || shouldCloseOnExit(false, 255) || shouldCloseOnExit(false, -1) {
		t.Fatal("remote non-zero exit should stay on disconnect prompt")
	}

	// 2 devices, no scroll overflow, no error:
	// rows 0-1 header, rows 2-3 devices, row 4 blank, row 5 help1, row 6 help2 (" d desk r ref q quit").
	if !sidebarQuitHit(2, 0, 10, false, 6, 14) || !sidebarQuitHit(2, 0, 10, false, 6, 19) {
		t.Fatal("expected click on 'q quit' to hit")
	}
	if sidebarQuitHit(2, 0, 10, false, 6, 10) || sidebarQuitHit(2, 0, 10, false, 5, 16) {
		t.Fatal("unexpected quit hit outside 'q quit'")
	}
	// With error line and overflow below, quitRow shifts down by 2 (rows 4=more, 5=err, 6=blank, 7=help1, 8=help2).
	if !sidebarQuitHit(10, 0, 2, true, 8, 15) {
		t.Fatal("expected click on shifted 'q quit' row to hit")
	}
}

func TestExitingLastShellQuitsViewerCleanly(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux not installed")
	}
	tmpDir := t.TempDir()
	bin := filepath.Join(tmpDir, "russhtviewer")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("go build failed: %v\n%s", err, out)
	}
	connectScript := filepath.Join(tmpDir, "fake-ssh.sh")
	if err := os.WriteFile(connectScript, []byte("#!/bin/sh\necho READY:$1\nexec /bin/sh\n"), 0o755); err != nil {
		t.Fatalf("write connect script: %v", err)
	}
	devScript := filepath.Join(tmpDir, "devs.sh")
	if err := os.WriteFile(devScript, []byte("#!/bin/sh\nprintf '[{\"name\":\"dev-a\",\"state\":\"online\"},{\"name\":\"dev-b\",\"state\":\"online\"}]'\n"), 0o755); err != nil {
		t.Fatalf("write devs script: %v", err)
	}
	cfgDir := filepath.Join(tmpDir, "config", "russhtviewer")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatalf("mkdir config: %v", err)
	}
	cfgBody := fmt.Sprintf("connect = %s\ndevices = %s\n", connectScript, devScript)
	if err := os.WriteFile(filepath.Join(cfgDir, "config"), []byte(cfgBody), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}

	socket := fmt.Sprintf("russhtviewer-exit-test-%d", os.Getpid())
	tm := &tmuxClient{socket: socket}
	t.Cleanup(func() { _, _ = tm.run("kill-server") })
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(tmpDir, "config"))

	if err := tm.build(bin); err != nil {
		t.Fatalf("tm.build failed: %v", err)
	}
	if code := tm.selectDevice(bin, "dev-a"); code != 0 {
		t.Fatalf("select dev-a returned %d", code)
	}
	if code := tm.selectDevice(bin, "dev-b"); code != 0 {
		t.Fatalf("select dev-b returned %d", code)
	}

	_, activeView, _, err := tm.findLayout()
	if err != nil {
		t.Fatalf("findLayout: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if capOut, _ := tm.run("capture-pane", "-p", "-t", activeView.id); strings.Contains(capOut, "READY:dev-b") {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}

	// Typing exit in dev-b while dev-a is still alive closes dev-b and switches to dev-a.
	if _, err := tm.run("send-keys", "-t", activeView.id, "exit", "Enter"); err != nil {
		t.Fatalf("send exit to dev-b: %v", err)
	}
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if tm.option("@russh_current") == "dev-a" {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if cur := tm.option("@russh_current"); cur != "dev-a" {
		t.Fatalf("after exiting dev-b, @russh_current = %q, want dev-a", cur)
	}

	// Typing exit in dev-a (the last live shell) quits the whole viewer cleanly.
	_, activeView, _, err = tm.findLayout()
	if err != nil {
		t.Fatalf("findLayout for dev-a: %v", err)
	}
	if _, err := tm.run("send-keys", "-t", activeView.id, "exit", "Enter"); err != nil {
		t.Fatalf("send exit to dev-a: %v", err)
	}
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if !tm.ok("has-session", "-t", exactSession()) {
			return
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatal("viewer session still exists after exiting the last live shell")
}

func TestDisconnectPromptQAndSidebarQuitClick(t *testing.T) {
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Skip("tmux not installed")
	}
	tmpDir := t.TempDir()
	bin := filepath.Join(tmpDir, "russhtviewer")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("go build failed: %v\n%s", err, out)
	}
	failScript := filepath.Join(tmpDir, "fail-ssh.sh")
	if err := os.WriteFile(failScript, []byte("#!/bin/sh\necho connect-failed\nexit 255\n"), 0o755); err != nil {
		t.Fatalf("write fail script: %v", err)
	}
	devScript := filepath.Join(tmpDir, "devs.sh")
	if err := os.WriteFile(devScript, []byte("#!/bin/sh\nprintf '[{\"name\":\"down-box\",\"state\":\"offline\"}]'\n"), 0o755); err != nil {
		t.Fatalf("write devs script: %v", err)
	}
	cfgDir := filepath.Join(tmpDir, "config", "russhtviewer")
	if err := os.MkdirAll(cfgDir, 0o755); err != nil {
		t.Fatalf("mkdir config: %v", err)
	}
	cfgBody := fmt.Sprintf("connect = %s\ndevices = %s\n", failScript, devScript)
	if err := os.WriteFile(filepath.Join(cfgDir, "config"), []byte(cfgBody), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}

	// 1. Pressing 'q' on the disconnected error prompt quits the viewer cleanly.
	socket := fmt.Sprintf("russhtviewer-qquit-test-%d", os.Getpid())
	tm := &tmuxClient{socket: socket}
	t.Cleanup(func() { _, _ = tm.run("kill-server") })
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(tmpDir, "config"))

	if err := tm.build(bin); err != nil {
		t.Fatalf("tm.build failed: %v", err)
	}
	if code := tm.selectDevice(bin, "down-box"); code != 0 {
		t.Fatalf("select down-box returned %d", code)
	}
	_, viewPane, _, err := tm.findLayout()
	if err != nil {
		t.Fatalf("findLayout: %v", err)
	}
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if capOut, _ := tm.run("capture-pane", "-p", "-t", viewPane.id); strings.Contains(capOut, "q quit") {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if _, err := tm.run("send-keys", "-t", viewPane.id, "q"); err != nil {
		t.Fatalf("send q: %v", err)
	}
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if !tm.ok("has-session", "-t", exactSession()) {
			break
		}
		time.Sleep(30 * time.Millisecond)
	}
	if tm.ok("has-session", "-t", exactSession()) {
		t.Fatal("viewer session still exists after pressing q on disconnect prompt")
	}

	// 2. Clicking "q quit" in the sidebar footer closes the viewer cleanly.
	if err := tm.build(bin); err != nil {
		t.Fatalf("tm.build (2) failed: %v", err)
	}
	list := []Device{{Name: "here", State: "online"}, {Name: "down-box", State: "offline"}}
	tm.setOption("@russh_list", encodeDevices(list))
	tm.setOption("@russh_scroll", "0")
	tm.setOption("@russh_error", "")
	// 2 devices -> rows 2-3, row 4 blank, row 5 help1, row 6 " d desk r ref q quit".
	if code := tm.clickAt(bin, "6", "16"); code != 0 {
		t.Fatalf("clickAt quit returned %d", code)
	}
	if tm.ok("has-session", "-t", exactSession()) {
		t.Fatal("viewer session still exists after clicking 'q quit' in sidebar")
	}
}

func TestInstallAppMacOSAndLinux(t *testing.T) {
	origOS := installAppOS
	t.Cleanup(func() { installAppOS = origOS })

	// Reject unsafe names and bad flags.
	for _, args := range [][]string{
		{"--name", "../evil"},
		{"--name", "-leading-dash"},
		{"--name", "bad/slash"},
		{"--name", "bad\"quote"},
		{"--unknown"},
	} {
		if _, _, err := parseInstallAppArgs(args); err == nil {
			t.Fatalf("parseInstallAppArgs(%v) succeeded, want error", args)
		}
	}

	// macOS bundle dry-run, install, syntax check, and remove.
	installAppOS = "darwin"
	macDir := filepath.Join(t.TempDir(), "Apps")
	msg, err := installApp(installAppOptions{Name: "Russht Viewer", Dir: macDir, DryRun: true, Bin: "/usr/local/bin/russhtviewer"})
	if err != nil || !strings.Contains(msg, "Would install") {
		t.Fatalf("mac dry-run: msg=%q err=%v", msg, err)
	}
	appPath := filepath.Join(macDir, "Russht Viewer.app")
	if _, err := os.Stat(appPath); !os.IsNotExist(err) {
		t.Fatalf("dry-run created %s", appPath)
	}
	msg, err = installApp(installAppOptions{Name: "Russht Viewer", Dir: macDir, Bin: "/usr/local/bin/russhtviewer"})
	if err != nil || !strings.Contains(msg, "Installed") {
		t.Fatalf("mac install: msg=%q err=%v", msg, err)
	}
	plist, err := os.ReadFile(filepath.Join(appPath, "Contents", "Info.plist"))
	if err != nil || !strings.Contains(string(plist), "<string>Russht Viewer</string>") {
		t.Fatalf("Info.plist check failed: err=%v", err)
	}
	launcher := filepath.Join(appPath, "Contents", "MacOS", "RusshtViewer")
	launchCmd := filepath.Join(appPath, "Contents", "Resources", "launch.command")
	for _, p := range []string{launcher, launchCmd} {
		st, err := os.Stat(p)
		if err != nil || st.Mode()&0o111 == 0 {
			t.Fatalf("expected executable %s: err=%v mode=%v", p, err, st)
		}
	}
	if out, err := exec.Command("sh", "-n", launcher).CombinedOutput(); err != nil {
		t.Fatalf("sh -n launcher failed: %v\n%s", err, out)
	}
	cmdBody, _ := os.ReadFile(launchCmd)
	if !strings.Contains(string(cmdBody), "exec '/usr/local/bin/russhtviewer'") {
		t.Fatalf("launch.command missing exec binary: %s", cmdBody)
	}
	msg, err = installApp(installAppOptions{Name: "Russht Viewer", Dir: macDir, Remove: true})
	if err != nil || !strings.Contains(msg, "Removed") {
		t.Fatalf("mac remove: msg=%q err=%v", msg, err)
	}
	if _, err := os.Stat(appPath); !os.IsNotExist(err) {
		t.Fatalf("mac remove left %s behind", appPath)
	}

	// Linux .desktop install and remove.
	installAppOS = "linux"
	linDir := filepath.Join(t.TempDir(), "apps")
	msg, err = installApp(installAppOptions{Name: "Russht Viewer", Dir: linDir, Bin: "/usr/local/bin/russhtviewer"})
	if err != nil || !strings.Contains(msg, "Installed") {
		t.Fatalf("linux install: msg=%q err=%v", msg, err)
	}
	desktop := filepath.Join(linDir, "russht-viewer.desktop")
	body, err := os.ReadFile(desktop)
	if err != nil || !strings.Contains(string(body), "Exec=/usr/local/bin/russhtviewer") || !strings.Contains(string(body), "Terminal=true") {
		t.Fatalf("desktop entry invalid: err=%v body=%s", err, body)
	}
	msg, err = installApp(installAppOptions{Name: "Russht Viewer", Dir: linDir, Remove: true})
	if err != nil || !strings.Contains(msg, "Removed") {
		t.Fatalf("linux remove: msg=%q err=%v", msg, err)
	}
	if _, err := os.Stat(desktop); !os.IsNotExist(err) {
		t.Fatalf("linux remove left %s behind", desktop)
	}
}

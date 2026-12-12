//go:build windows

package platform

import (
	"errors"
	"os"
	"strings"
	"testing"
	"unicode/utf16"

	"golang.org/x/sys/windows"
)

// requireElevatedTaskState 跳过无法读写任务状态文件的普通用户：该文件
// DACL 只授予 SYSTEM/Administrators，复用路径需要再次读取和覆盖它。
func requireElevatedTaskState(t *testing.T) {
	t.Helper()
	if !windows.GetCurrentProcessToken().IsElevated() {
		t.Skip("普通 Windows 用户无法读取/覆盖 SYSTEM-only 的任务状态文件")
	}
}

func TestHelperTaskNameForSID(t *testing.T) {
	const sid = "S-1-5-21-1004336348-1177238915-682003330-1001"
	want := "AxivowAgentHelper-" + sid
	if got := helperTaskNameForSID(sid); got != want {
		t.Fatalf("helperTaskNameForSID = %q, want %q", got, want)
	}
}

func TestHelperTaskNameForSIDReplacesUnsafeCharacters(t *testing.T) {
	got := helperTaskNameForSID(" S-1-5-21/1 2\\3 ")
	want := "AxivowAgentHelper-S-1-5-21-1-2-3"
	if got != want {
		t.Fatalf("helperTaskNameForSID = %q, want %q", got, want)
	}
	if got := helperTaskNameForSID(""); got != "AxivowAgentHelper-unknown" {
		t.Fatalf("empty SID name = %q", got)
	}
}

func TestEscapeTaskXML(t *testing.T) {
	got := escapeTaskXML(`A&B<C>D"E'F`)
	want := "A&amp;B&lt;C&gt;D&quot;E&apos;F"
	if got != want {
		t.Fatalf("escapeTaskXML = %q, want %q", got, want)
	}
}

func TestHelperTaskXMLContainsRequiredDefinition(t *testing.T) {
	previous := helperStateDir
	helperStateDir = stateDirPath
	t.Cleanup(func() { helperStateDir = previous })

	xmlContent := helperTaskXML(
		`C:\Program Files\A&B\axivow.exe`,
		`C:\Users\alice\.axivow\agent.yaml`,
		`DOMAIN\alice`,
		"AxivowAgentHelper-S-1-5-21-1",
	)
	for _, want := range []string{
		`<UserId>DOMAIN\alice</UserId>`,
		"<LogonType>InteractiveToken</LogonType>",
		"<RunLevel>LeastPrivilege</RunLevel>",
		"<MultipleInstancesPolicy>IgnoreNew</MultipleInstancesPolicy>",
		"<DisallowStartIfOnBatteries>false</DisallowStartIfOnBatteries>",
		"<StopIfGoingOnBatteries>false</StopIfGoingOnBatteries>",
		"<ExecutionTimeLimit>PT0S</ExecutionTimeLimit>",
		`<Command>%SystemRoot%\System32\wscript.exe</Command>`,
		"<LogonTrigger>",
		`<Actions Context="Author">`,
		`xml version ` + helperTaskXMLVersion,
		`C:\ProgramData\Axivow\helper-hidden.vbs`,
		`C:\Program Files\A&amp;B\axivow.exe`,
	} {
		if !strings.Contains(xmlContent, want) {
			t.Errorf("任务 XML 缺少 %q\n%s", want, xmlContent)
		}
	}
	// The UserId appears in both the principal and the logon trigger.
	if got := strings.Count(xmlContent, `<UserId>DOMAIN\alice</UserId>`); got != 2 {
		t.Errorf("UserId 出现 %d 次, want 2", got)
	}
}

func TestHelperTaskXMLEscapesArguments(t *testing.T) {
	previous := helperStateDir
	helperStateDir = stateDirPath
	t.Cleanup(func() { helperStateDir = previous })

	xmlContent := helperTaskXML(
		`C:\A&B\axivow.exe`,
		`C:\Users\a"b<c>d.yaml`,
		`DOMAIN\alice`,
		"AxivowAgentHelper-S-1-5-21-1",
	)
	arguments := xmlContent[strings.Index(xmlContent, "<Arguments>"):strings.Index(xmlContent, "</Arguments>")]
	for _, want := range []string{"&amp;", "&quot;", "&lt;", "&gt;"} {
		if !strings.Contains(arguments, want) {
			t.Errorf("Arguments 未转义 %q: %s", want, arguments)
		}
	}
	if strings.Contains(xmlContent, `a"b<c>d`) {
		t.Errorf("XML 含未转义的用户配置路径: %s", xmlContent)
	}
}

func TestHelperTaskXMLBytesAreUTF16LEWithBOM(t *testing.T) {
	content := "<Task>中文 & \"quoted\"</Task>"
	data := helperTaskXMLBytes(content)
	if len(data) < 2 || data[0] != 0xFF || data[1] != 0xFE {
		t.Fatalf("缺少 UTF-16 LE BOM: % X", data[:min(len(data), 4)])
	}
	units := make([]uint16, (len(data)-2)/2)
	for i := range units {
		units[i] = uint16(data[2+i*2]) | uint16(data[3+i*2])<<8
	}
	if got := string(utf16.Decode(units)); got != content {
		t.Fatalf("解码结果 = %q, want %q", got, content)
	}
}

func TestHelperTaskNamesForHomesWith(t *testing.T) {
	resolve := func(home string) (string, error) {
		switch home {
		case `C:\Users\alice`:
			return "S-1-5-21-1", nil
		case `C:\Users\bob`:
			return "S-1-5-21-2", nil
		}
		return "", errors.New("unresolved")
	}
	got := helperTaskNamesForHomesWith(
		[]string{`C:\Users\alice`, ` `, `C:\Users\ghost`, `C:\Users\bob`, `C:\Users\alice`},
		resolve,
	)
	want := []string{
		"AxivowAgentHelper-S-1-5-21-1",
		"AxivowAgentHelper-S-1-5-21-2",
		helperTaskName,
		bootTaskName,
	}
	if strings.Join(got, ",") != strings.Join(want, ",") {
		t.Fatalf("任务名 = %v, want %v", got, want)
	}
}

func init() {
	// 测试环境不终止本机真实 helper 进程。
	terminateHelperProcesses = func() {}
}

func TestRemoveHelperTasksReportsNotInstalled(t *testing.T) {
	previousDir := helperStateDir
	helperStateDir = t.TempDir()
	t.Cleanup(func() { helperStateDir = previousDir })

	previous := runServiceCommand
	var calls []string
	runServiceCommand = func(name string, args ...string) error {
		calls = append(calls, name+" "+strings.Join(args, " "))
		return errors.New("task does not exist")
	}
	t.Cleanup(func() { runServiceCommand = previous })

	if err := RemoveHelperTasks(nil); !errors.Is(err, ErrNotInstalled) {
		t.Fatalf("RemoveHelperTasks = %v, want ErrNotInstalled", err)
	}
	for _, call := range calls {
		if strings.Contains(call, "/Delete") {
			t.Fatalf("任务不存在时不应调用 Delete: %v", calls)
		}
	}
}

func TestRemoveHelperTasksDeletesLegacyTask(t *testing.T) {
	previousDir := helperStateDir
	helperStateDir = t.TempDir()
	t.Cleanup(func() { helperStateDir = previousDir })

	previous := runServiceCommand
	var calls []string
	const legacyTask = "AxivowAgentHelper"
	runServiceCommand = func(name string, args ...string) error {
		calls = append(calls, name+" "+strings.Join(args, " "))
		if len(args) >= 3 && (args[0] == "/Query" || args[0] == "/End" || args[0] == "/Delete") && args[2] == legacyTask {
			return nil
		}
		return errors.New("task does not exist")
	}
	t.Cleanup(func() { runServiceCommand = previous })

	if err := RemoveHelperTasks(nil); err != nil {
		t.Fatalf("RemoveHelperTasks: %v", err)
	}
	want := "schtasks.exe /Delete /TN " + legacyTask + " /F"
	found := false
	for _, call := range calls {
		if call == want {
			found = true
		}
	}
	if !found {
		t.Fatalf("未删除旧版任务，调用: %v", calls)
	}
}

func TestRemoveHelperTasksDeletesPerUserTask(t *testing.T) {
	previousDir := helperStateDir
	helperStateDir = t.TempDir()
	t.Cleanup(func() { helperStateDir = previousDir })

	home := t.TempDir()
	sid, err := helperHomeOwnerSID(home)
	if err != nil {
		t.Skipf("无法解析临时目录属主 SID: %v", err)
	}
	taskName := helperTaskNameForSID(sid)

	previous := runServiceCommand
	var calls []string
	runServiceCommand = func(name string, args ...string) error {
		calls = append(calls, name+" "+strings.Join(args, " "))
		if len(args) >= 3 && args[2] == taskName {
			switch args[0] {
			case "/Query", "/End", "/Delete":
				return nil
			}
		}
		return errors.New("task does not exist")
	}
	t.Cleanup(func() { runServiceCommand = previous })

	// Bookkeeping files are removed together with the task.
	stateFile := helperTaskStateFile(taskName)
	if err := os.WriteFile(stateFile, []byte("<Task/>"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := RemoveHelperTasks([]string{home}); err != nil {
		t.Fatalf("RemoveHelperTasks: %v", err)
	}
	want := "schtasks.exe /Delete /TN " + taskName + " /F"
	found := false
	endFound := false
	for _, call := range calls {
		if call == want {
			found = true
		}
		if call == "schtasks.exe /End /TN "+taskName {
			endFound = true
		}
	}
	if !found {
		t.Fatalf("未删除 %s，调用: %v", taskName, calls)
	}
	if !endFound {
		t.Fatalf("删除前应 /End 停止运行中的 helper，调用: %v", calls)
	}
	if _, err := os.Stat(stateFile); !os.IsNotExist(err) {
		t.Fatalf("任务状态文件仍存在: %v", err)
	}
}

func TestRemoveUserRepairTimerNoop(t *testing.T) {
	if err := RemoveUserRepairTimer(); err != nil {
		t.Fatalf("RemoveUserRepairTimer = %v, want nil", err)
	}
}

// fakeSchtasks records calls and simulates task existence without touching the
// real Task Scheduler.
type fakeSchtasks struct {
	exists  map[string]bool
	creates int
	runs    int
	deletes []string
}

func (f *fakeSchtasks) command(name string, args ...string) error {
	if name != "schtasks.exe" || len(args) < 2 {
		return errors.New("unexpected command")
	}
	taskName := ""
	if len(args) >= 3 {
		taskName = args[2]
	}
	switch args[0] {
	case "/Query":
		if f.exists[taskName] {
			return nil
		}
		return errors.New("task does not exist")
	case "/Create":
		f.creates++
		f.exists[taskName] = true
		if len(args) < 5 || args[3] != "/XML" {
			return errors.New("unexpected /Create arguments")
		}
		return nil
	case "/Run":
		f.runs++
		return nil
	case "/Delete":
		delete(f.exists, taskName)
		f.deletes = append(f.deletes, taskName)
		return nil
	}
	return errors.New("unexpected arguments")
}

func TestEnsureHelperForUserCreatesThenReusesTask(t *testing.T) {
	requireElevatedTaskState(t)
	previousDir := helperStateDir
	helperStateDir = t.TempDir()
	t.Cleanup(func() { helperStateDir = previousDir })

	home := t.TempDir()
	if _, err := helperHomeOwnerSID(home); err != nil {
		t.Skipf("当前测试身份无法从临时目录解析用户 SID: %v", err)
	}
	fake := &fakeSchtasks{exists: map[string]bool{}}
	previous := runServiceCommand
	runServiceCommand = fake.command
	t.Cleanup(func() { runServiceCommand = previous })

	exePath := `C:\Program Files\Axivow\axivow-agent.exe`
	userConfig := `C:\Users\alice\.axivow\agent.yaml`

	res, err := EnsureHelperForUser(home, exePath, userConfig)
	if err != nil {
		t.Fatalf("首次注册: %v", err)
	}
	if !res.Installed || !res.Created || res.Updated {
		t.Fatalf("首次结果 = %+v, want Installed+Created", res)
	}
	if !res.Started {
		t.Fatalf("已登录用户应尝试立即启动: %+v", res)
	}
	if fake.creates != 1 {
		t.Fatalf("首次 /Create 次数 = %d, want 1", fake.creates)
	}

	// Second run with identical content must not rebuild the task.
	res, err = EnsureHelperForUser(home, exePath, userConfig)
	if err != nil {
		t.Fatalf("重复注册: %v", err)
	}
	if !res.Installed || res.Created || res.Updated {
		t.Fatalf("重复结果 = %+v, want 仅 Installed", res)
	}
	if fake.creates != 1 {
		t.Fatalf("内容未变化时 /Create 次数 = %d, want 1", fake.creates)
	}

	// A changed config path rewrites the task.
	res, err = EnsureHelperForUser(home, exePath, `C:\Users\alice\.axivow\agent-v2.yaml`)
	if err != nil {
		t.Fatalf("更新注册: %v", err)
	}
	if !res.Updated || res.Created {
		t.Fatalf("更新结果 = %+v, want 仅 Updated", res)
	}
	if fake.creates != 2 {
		t.Fatalf("内容变化时 /Create 次数 = %d, want 2", fake.creates)
	}
	if fake.runs != 3 {
		t.Fatalf("/Run 次数 = %d, want 3", fake.runs)
	}
}

func TestEnsureHelperForUserWritesUTF16TaskXML(t *testing.T) {
	previousDir := helperStateDir
	helperStateDir = t.TempDir()
	t.Cleanup(func() { helperStateDir = previousDir })

	home := t.TempDir()
	if _, err := helperHomeOwnerSID(home); err != nil {
		t.Skipf("当前测试身份无法从临时目录解析用户 SID: %v", err)
	}
	var xmlBytes []byte
	fake := &fakeSchtasks{exists: map[string]bool{}}
	previous := runServiceCommand
	runServiceCommand = func(name string, args ...string) error {
		if len(args) >= 5 && args[0] == "/Create" && args[3] == "/XML" {
			data, err := os.ReadFile(args[4])
			if err != nil {
				return err
			}
			xmlBytes = data
		}
		return fake.command(name, args...)
	}
	t.Cleanup(func() { runServiceCommand = previous })

	if _, err := EnsureHelperForUser(home, `C:\A&B\agent.exe`, `C:\Users\alice\.axivow\agent.yaml`); err != nil {
		t.Fatalf("EnsureHelperForUser: %v", err)
	}
	if len(xmlBytes) < 2 || xmlBytes[0] != 0xFF || xmlBytes[1] != 0xFE {
		t.Fatalf("任务 XML 缺少 UTF-16 LE BOM: % X", xmlBytes[:min(len(xmlBytes), 4)])
	}
	units := make([]uint16, (len(xmlBytes)-2)/2)
	for i := range units {
		units[i] = uint16(xmlBytes[2+i*2]) | uint16(xmlBytes[3+i*2])<<8
	}
	decoded := string(utf16.Decode(units))
	if !strings.Contains(decoded, `C:\A&amp;B\agent.exe`) {
		t.Fatalf("任务 XML 未转义 exe 路径: %s", decoded)
	}
	if strings.Contains(decoded, `C:\A&B\agent.exe`) {
		t.Fatalf("任务 XML 含未转义 & : %s", decoded)
	}
}

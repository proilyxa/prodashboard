//go:build windows

package traywin

import (
	"context"
	_ "embed"
	"errors"
	"fmt"
	"log"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"fyne.io/systray"
	"golang.org/x/sys/windows"

	"github.com/proilyxa/prodashboard/internal/gpu"
	"github.com/proilyxa/prodashboard/internal/gpuagent"
	"github.com/proilyxa/prodashboard/internal/update"
)

//go:embed icon.ico
var iconICO []byte

func Run(version string) {
	setupLogFile()
	exe := update.Executable()
	owner, rolledBack := update.Begin(version, exe)
	if !owner {
		log.Print("another copy of this program is already running")
		return
	}
	var err error
	switch {
	case rolledBack:
		err = update.Relaunch(exe)
	case runTray(version, exe):
		err = update.RelaunchUpdated(exe)
	}
	if err != nil {
		log.Printf("restart: %v", err)
	}
}

func runTray(version, exe string) (restart bool) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	agent := gpuagent.New(ctx, version, exe, false)
	failed, done := make(chan error, 1), make(chan struct{})
	var userQuit atomic.Bool
	go func() {
		defer close(done)
		var err error
		if restart, err = agent.Run(); err != nil {
			failed <- err
			return
		}
		systray.Quit()
	}()
	systray.Run(func() { onReady(version, agent, failed, func() { userQuit.Store(true); systray.Quit() }) }, func() {})
	cancel()
	<-done
	return restart && !userQuit.Load()
}

func setupLogFile() {
	exe, err := os.Executable()
	if err != nil {
		return
	}
	f, err := os.OpenFile(filepath.Join(filepath.Dir(exe), "gpu-agent.log"),
		os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return
	}
	log.SetOutput(f)
}

func onReady(version string, agent *gpuagent.Agent, stopped <-chan error, exit func()) {
	systray.SetIcon(iconICO)
	systray.SetTitle("GPU agent")
	systray.SetTooltip("ProDashboard GPU agent")

	status := systray.AddMenuItem("GPU agent: running", "")
	status.Disable()
	systray.AddMenuItem("Version "+version, "").Disable()
	updates := systray.AddMenuItem("Check for updates", "Get the latest release from GitHub")
	systray.AddSeparator()
	auto := systray.AddMenuItemCheckbox("Run at startup", "Start automatically when you log in", schtasks.state() == taskPresent)
	cfgItem := systray.AddMenuItem("Open config", "Edit gpu-agent.json — restart the agent to apply")
	logItem := systray.AddMenuItem("Open log", "Open gpu-agent.log")
	systray.AddSeparator()
	quit := systray.AddMenuItem("Quit", "Stop the agent and exit")

	go func() {
		// The change may wait for a UAC prompt, and Quit must keep working meanwhile.
		changed := make(chan bool, 1)
		phase, checkDone := notChecked, make(chan error, 1)
		shown, seenError := "", ""
		refresh := time.NewTicker(updateRefresh)
		defer refresh.Stop()
		for {
			state := agent.UpdateState()
			phase, seenError = phaseAfter(state, phase, seenError), state.Error
			if title, enabled := updateItem(state, phase); title != shown {
				shown = title
				updates.SetTitle(title)
				if enabled {
					updates.Enable()
				} else {
					updates.Disable()
				}
			}
			select {
			case <-refresh.C:
			case <-updates.ClickedCh:
				if phase == checked && state.Available {
					phase = notChecked
					if err := agent.UpgradeTo(*state.Latest); err != nil {
						log.Printf("update: %v", err)
					}
					continue
				}
				phase = checking
				go func() { checkDone <- agent.CheckUpdate() }()
			case err := <-checkDone:
				phase = checked
				if err != nil {
					log.Printf("update check: %v", err)
					phase = checkFailed
				}
			case <-auto.ClickedCh:
				auto.Disable()
				go func(was bool) { changed <- toggleAutostart(was) }(auto.Checked())
			case on := <-changed:
				if on {
					auto.Check()
				} else {
					auto.Uncheck()
				}
				auto.Enable()
			case err := <-stopped:
				log.Printf("gpu-agent server: %v", err)
				status.SetTitle("GPU agent: stopped, see the log")
				updates.Hide()
			case <-cfgItem.ClickedCh:
				openFile(gpu.ConfigPath())
			case <-logItem.ClickedCh:
				openFile(logPath())
			case <-quit.ClickedCh:
				exit()
				return
			}
		}
	}()
}

// An update can also be started from the dashboard, so the item follows the state by itself.
const updateRefresh = 2 * time.Second

func logPath() string {
	exe, err := os.Executable()
	if err != nil {
		return "gpu-agent.log"
	}
	return filepath.Join(filepath.Dir(exe), "gpu-agent.log")
}

// Through explorer.exe: Windows 11 does not start packaged editors from an elevated process.
// HideWindow would hide the editor itself.
func openFile(path string) {
	c := exec.Command("explorer.exe", path)
	c.SysProcAttr = &syscall.SysProcAttr{CreationFlags: 0x08000000}
	if err := c.Start(); err != nil {
		log.Printf("open %s: %v", path, err)
	}
}

const (
	schtasksWait = 15 * time.Second
	elevatedWait = 30 * time.Second
)

var schtasks = scheduler{
	run: func(args ...string) (string, error) {
		ctx, cancel := context.WithTimeout(context.Background(), schtasksWait)
		defer cancel()
		c := exec.CommandContext(ctx, "schtasks", args...)
		c.WaitDelay = time.Second
		hide(c)
		out, err := c.CombinedOutput()
		return oemText(out), err
	},
	elevated: func(args ...string) error { return runElevated("schtasks.exe", args) },
	notFound: []string{
		systemMessage(windows.ERROR_FILE_NOT_FOUND),
		"The system cannot find the file specified",
	},
	logf: log.Printf,
}

func toggleAutostart(was bool) bool {
	if err := setAutostart(!was); err != nil {
		log.Printf("run at startup: %v", err)
		switch schtasks.state() {
		case taskPresent:
			return true
		case taskAbsent:
			return false
		}
		return was
	}
	if was {
		log.Printf("run at startup: disabled")
	} else {
		log.Printf("run at startup: enabled")
	}
	return !was
}

func setAutostart(on bool) error {
	if !on {
		return schtasks.remove()
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return fmt.Errorf("current user: %w", err)
	}
	f, err := os.CreateTemp("", "gpu-agent-task-*.xml")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(utf16File(taskXML(exe, user.User.Sid.String())))
	if err := errors.Join(err, f.Close()); err != nil {
		return err
	}
	return schtasks.create(f.Name())
}

func systemMessage(code syscall.Errno) string {
	buf := make([]uint16, 512)
	n, err := windows.FormatMessage(windows.FORMAT_MESSAGE_FROM_SYSTEM|windows.FORMAT_MESSAGE_IGNORE_INSERTS,
		0, uint32(code), 0, buf, nil)
	if err != nil {
		return ""
	}
	return strings.TrimRight(windows.UTF16ToString(buf[:n]), ". \r\n")
}

func oemText(b []byte) string {
	const cpOEM = 1
	if len(b) == 0 {
		return ""
	}
	n, err := windows.MultiByteToWideChar(cpOEM, 0, &b[0], int32(len(b)), nil, 0)
	if err != nil || n == 0 {
		return string(b)
	}
	u := make([]uint16, n)
	if _, err := windows.MultiByteToWideChar(cpOEM, 0, &b[0], int32(len(b)), &u[0], n); err != nil {
		return string(b)
	}
	return windows.UTF16ToString(u)
}

var procShellExecuteEx = windows.NewLazySystemDLL("shell32.dll").NewProc("ShellExecuteExW")

type shellExecuteInfo struct {
	size       uint32
	mask       uint32
	hwnd       uintptr
	verb       *uint16
	file       *uint16
	parameters *uint16
	directory  *uint16
	show       int32
	instApp    uintptr
	idList     uintptr
	class      *uint16
	keyClass   uintptr
	hotKey     uint32
	icon       uintptr
	process    windows.Handle
}

func runElevated(name string, args []string) error {
	const (
		seeMaskNoCloseProcess = 0x40
		seeMaskNoAsync        = 0x100
	)
	dir, err := windows.GetSystemDirectory()
	if err != nil {
		return err
	}
	info := shellExecuteInfo{mask: seeMaskNoCloseProcess | seeMaskNoAsync, show: windows.SW_HIDE}
	info.size = uint32(unsafe.Sizeof(info))
	for _, p := range []struct {
		dst **uint16
		s   string
	}{{&info.verb, "runas"}, {&info.file, filepath.Join(dir, name)}, {&info.parameters, windows.ComposeCommandLine(args)}} {
		if *p.dst, err = windows.UTF16PtrFromString(p.s); err != nil {
			return err
		}
	}
	if ok, _, err := procShellExecuteEx.Call(uintptr(unsafe.Pointer(&info))); ok == 0 {
		return err
	}
	if info.process == 0 {
		return errors.New("no process was started")
	}
	defer windows.CloseHandle(info.process)
	event, err := windows.WaitForSingleObject(info.process, uint32(elevatedWait.Milliseconds()))
	if err != nil {
		return err
	}
	if event != windows.WAIT_OBJECT_0 {
		return fmt.Errorf("%s did not finish in %s", name, elevatedWait)
	}
	var code uint32
	if err := windows.GetExitCodeProcess(info.process, &code); err != nil {
		return err
	}
	if code != 0 {
		return fmt.Errorf("%s: exit code %d", name, code)
	}
	return nil
}

func hide(c *exec.Cmd) {
	c.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000}
}

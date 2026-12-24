package winsys

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"

	"github.com/miekg/dns"
	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"

	"shh/internal/addon"
	"shh/internal/dashboard"
)

const uninstallKey = `SOFTWARE\Microsoft\Windows\CurrentVersion\Uninstall\Shh`

func folder(id *windows.KNOWNFOLDERID, fallback string) string {
	if p, err := windows.KnownFolderPath(id, windows.KF_FLAG_DEFAULT); err == nil {
		return p
	}
	return fallback
}

func installDir() string {
	return filepath.Join(folder(windows.FOLDERID_ProgramFiles, `C:\Program Files`), "Shh")
}

// dataDir is inside Program Files, not ProgramData, because only
// administrators can write there and the service trusts these files.
func dataDir() string { return filepath.Join(installDir(), "data") }

func addonDir() string { return filepath.Join(installDir(), "youtube-addon") }

func shortcut() string {
	return filepath.Join(folder(windows.FOLDERID_CommonPrograms, `C:\ProgramData\Microsoft\Windows\Start Menu\Programs`), "Shh ad blocker.url")
}

func Installed() bool {
	_, err := os.Stat(filepath.Join(installDir(), "shh.exe"))
	return err == nil
}

// Install copies this program into place, starts the service and checks that
// blocking really works. On failure it removes everything again.
func Install(version string) error {
	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("Shh needs administrator rights: %w", err)
	}
	defer m.Disconnect()
	if err := install(m, version); err != nil {
		return errors.Join(err, remove(m))
	}
	return nil
}

func install(m *mgr.Mgr, version string) error {
	if err := stopService(m); err != nil {
		return err
	}
	exe := filepath.Join(installDir(), "shh.exe")
	if err := os.MkdirAll(dataDir(), 0o755); err != nil {
		return err
	}
	if err := copySelf(exe); err != nil {
		return err
	}

	if err := addon.Write(addonDir(), version); err != nil {
		return fmt.Errorf("copying the YouTube add-on: %w", err)
	}

	s, err := m.OpenService(serviceName)
	if err != nil {
		s, err = m.CreateService(serviceName, exe, mgr.Config{
			DisplayName: "Shh ad blocker",
			Description: "Blocks ads and trackers in every browser and app on this computer.",
			StartType:   mgr.StartAutomatic,
		}, "service")
		if err != nil {
			return fmt.Errorf("creating the service: %w", err)
		}
	}
	defer s.Close()
	// If it ever crashes, Windows starts it again within a second.
	if err := s.SetRecoveryActions([]mgr.RecoveryAction{
		{Type: mgr.ServiceRestart, Delay: time.Second},
		{Type: mgr.ServiceRestart, Delay: 5 * time.Second},
		{Type: mgr.ServiceRestart, Delay: time.Minute},
	}, 86400); err != nil {
		return err
	}
	if err := s.SetRecoveryActionsOnNonCrashFailures(true); err != nil {
		return err
	}
	if err := s.Start(); err != nil {
		return fmt.Errorf("starting the service: %w", err)
	}
	if err := verify(); err != nil {
		return err
	}
	return register(exe, version)
}

func copySelf(dst string) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	if a, err := os.Stat(self); err == nil {
		if b, err := os.Stat(dst); err == nil && os.SameFile(a, b) {
			return nil
		}
	}
	in, err := os.Open(self)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".new"
	out, err := os.Create(tmp)
	if err != nil {
		return err
	}
	_, err = io.Copy(out, in)
	if cerr := out.Close(); err == nil {
		err = cerr
	}
	// The old copy can stay locked for a moment after its service stops.
	for i := 0; err == nil && i < 20; i++ {
		if err = os.Rename(tmp, dst); err == nil {
			return nil
		}
		if i < 19 {
			err = nil
			time.Sleep(250 * time.Millisecond)
		}
	}
	os.Remove(tmp)
	return fmt.Errorf("copying the program: %w", err)
}

// verify waits until the service answers a known ad domain with "nowhere" and
// every internet connection is covered.
func verify() error {
	last := errors.New("the service did not start")
	for deadline := time.Now().Add(40 * time.Second); time.Now().Before(deadline); time.Sleep(500 * time.Millisecond) {
		q := new(dns.Msg).SetQuestion("ad.doubleclick.net.", dns.TypeA)
		if _, err := dns.Exchange(q, loop4+":53"); err != nil {
			last = fmt.Errorf("the blocker is not answering: %w", err)
			continue
		}
		list, err := currentAdapters()
		if err != nil {
			last = fmt.Errorf("the control page is not answering: %w", err)
			continue
		}
		last = nil
		for _, a := range list {
			if !a.Protected && !a.OwnDNS {
				last = fmt.Errorf("%s could not be switched to Shh", a.Name)
			}
		}
		if last == nil {
			return nil
		}
	}
	return last
}

func currentAdapters() ([]dashboard.Adapter, error) {
	resp, err := (&http.Client{Timeout: 3 * time.Second, Transport: &http.Transport{}}).Get(dashboard.URL + "api/status")
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	var s struct{ Adapters []dashboard.Adapter }
	return s.Adapters, json.NewDecoder(resp.Body).Decode(&s)
}

func register(exe, version string) error {
	k, _, err := registry.CreateKey(registry.LOCAL_MACHINE, uninstallKey, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	for name, v := range map[string]string{
		"DisplayName":          "Shh ad blocker",
		"DisplayVersion":       version,
		"DisplayIcon":          exe,
		"Publisher":            "Shh",
		"InstallLocation":      installDir(),
		"UninstallString":      `"` + exe + `" uninstall`,
		"QuietUninstallString": `"` + exe + `" uninstall --quiet`,
	} {
		if err := k.SetStringValue(name, v); err != nil {
			return err
		}
	}
	for _, name := range []string{"NoModify", "NoRepair"} {
		if err := k.SetDWordValue(name, 1); err != nil {
			return err
		}
	}
	return os.WriteFile(shortcut(), []byte("[InternetShortcut]\r\nURL="+dashboard.URL+"\r\nIconFile="+exe+"\r\nIconIndex=0\r\n"), 0o644)
}

// Uninstall restores the DNS settings and removes every trace.
func Uninstall() error {
	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("Shh needs administrator rights: %w", err)
	}
	defer m.Disconnect()
	return remove(m)
}

func remove(m *mgr.Mgr) error {
	err := stopService(m)
	// The service does this as it stops. Doing it again covers a service that
	// was killed or never ran.
	if rerr := RestoreDNS(); rerr != nil {
		// Keep the files: they hold the settings still to be restored.
		return errors.Join(err, fmt.Errorf("restoring DNS settings: %w", rerr))
	}
	if err != nil {
		return err
	}
	if s, err := m.OpenService(serviceName); err == nil {
		err = s.Delete()
		s.Close()
		if err != nil {
			return fmt.Errorf("removing the service: %w", err)
		}
	}
	registry.DeleteKey(registry.LOCAL_MACHINE, uninstallKey)
	os.Remove(shortcut())
	if os.RemoveAll(installDir()) != nil {
		// We are running from that folder; let cmd remove it once we exit.
		sys, err := windows.GetSystemDirectory()
		if err != nil {
			return err
		}
		cmd := exec.Command(sys + `\cmd.exe`)
		cmd.Dir = sys
		cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true,
			CmdLine: `cmd.exe /d /c ping -n 4 127.0.0.1 >nul & rmdir /s /q "` + installDir() + `"`}
		return cmd.Start()
	}
	return nil
}

// RestoreDNS puts every adapter's DNS settings back.
func RestoreDNS() error { return guardFor(dataDir(), true).Restore() }

func stopService(m *mgr.Mgr) error {
	s, err := m.OpenService(serviceName)
	if err != nil {
		return nil // not installed
	}
	defer s.Close()
	s.Control(svc.Stop)
	for range 60 {
		st, err := s.Query()
		if err != nil {
			return err
		}
		if st.State == svc.Stopped {
			return nil
		}
		time.Sleep(500 * time.Millisecond)
	}
	return errors.New("the Shh service did not stop; restart the laptop and try again")
}

// OpenDashboard goes through Explorer so the browser runs as the normal user,
// not with the installer's administrator rights.
func OpenDashboard() {
	if dir, err := windows.GetWindowsDirectory(); err == nil {
		exec.Command(dir+`\explorer.exe`, dashboard.URL).Start()
	}
}

func Ask(text string) bool {
	return box(text, windows.MB_YESNO|windows.MB_ICONQUESTION) == 6 // IDYES
}
func Tell(text string) { box(text, windows.MB_OK|windows.MB_ICONINFORMATION) }
func Warn(text string) { box(text, windows.MB_OK|windows.MB_ICONERROR) }

func box(text string, style uint32) int32 {
	t, _ := windows.UTF16PtrFromString(text)
	c, _ := windows.UTF16PtrFromString("Shh ad blocker")
	r, _ := windows.MessageBox(0, t, c, style|windows.MB_SETFOREGROUND)
	return r
}

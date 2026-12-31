package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"runtime"

	"github.com/proilyxa/prodashboard/internal/config"
	"github.com/proilyxa/prodashboard/internal/installer"
	"github.com/proilyxa/prodashboard/internal/store"
	"github.com/proilyxa/prodashboard/internal/update"
)

const usage = `ProDashboard, a home server dashboard

Usage:
  prodashboard                    run in this terminal, Ctrl+C stops it
  prodashboard install [flags]    install as a service that starts with the system
      --no-autostart              do not start it with the system
      --addr :3011                address and port of the page
      --dir /opt/prodashboard     folder for the program and its data
  prodashboard uninstall          remove the program, keep settings and history
      --purge                     remove settings and history too
  prodashboard start|stop|restart|status
  prodashboard update             install the latest release from GitHub
  prodashboard reset-password     remove a forgotten password
  prodashboard gpu-agent          GPU agent for virtual machines, see docs/gpu-agent.md
  prodashboard version
`

func runCommand(name string, args []string) error {
	switch name {
	case "help", "-h", "--help":
		fmt.Print(usage)
		return nil
	case "version", "-v", "--version":
		fmt.Println(buildVersion())
		return nil
	case "install":
		return runInstall(args)
	case "uninstall":
		return runUninstall(args)
	}
	if len(args) > 0 {
		return fmt.Errorf("%s takes no arguments", name)
	}
	switch name {
	case "start", "stop", "restart", "status":
		return installer.Control(name)
	case "update":
		return runUpdate()
	case "reset-password":
		return resetPassword()
	}
	return fmt.Errorf("unknown command %q\n\n%s", name, usage)
}

func runInstall(args []string) error {
	o := installer.Options{}
	f := flag.NewFlagSet("install", flag.ContinueOnError)
	f.BoolVar(&o.NoAutostart, "no-autostart", false, "do not start with the system")
	f.StringVar(&o.Addr, "addr", "", "address and port of the page (default "+config.DefaultAddr+")")
	f.StringVar(&o.Dir, "dir", installer.DefaultDir, "folder for the program and its data")
	if err := f.Parse(args); err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if f.NArg() > 0 {
		return fmt.Errorf("unexpected argument %q", f.Arg(0))
	}
	o.Dir = filepath.Clean(o.Dir)
	return installer.Install(update.Executable(), o)
}

func runUninstall(args []string) error {
	purge := len(args) == 1 && args[0] == "--purge"
	if len(args) > 0 && !purge {
		return errors.New("uninstall takes only --purge")
	}
	return installer.Uninstall(purge)
}

func runUpdate() error {
	if inDocker() {
		return errors.New("in Docker, update the image: docker compose pull && docker compose up -d")
	}
	if runtime.GOOS == "windows" {
		return errors.New("on Windows, use the Update button in Settings → GPUs of the dashboard")
	}
	exe := update.Executable()
	u := update.New(buildVersion(), exe, false, nil)
	if err := u.Check(context.Background()); err != nil {
		return err
	}
	st := u.State()
	if st.Mode == update.ModeNative && !st.Available {
		fmt.Printf("%s is the latest version\n", st.Current)
		return nil
	}
	rel, err := u.Install(context.Background())
	if err != nil {
		return err
	}
	fmt.Printf("Updated %s to %s\n", st.Current, rel.Version)
	restarted, err := installer.Restart(exe)
	if err == nil && !restarted {
		fmt.Println("Restart ProDashboard to use it")
	}
	return err
}

func resetPassword() error {
	if _, err := loadEnvFile(); err != nil {
		return err
	}
	cfg := config.Load()
	if _, err := os.Stat(cfg.DBPath); err != nil {
		return fmt.Errorf("database: %w", err)
	}
	st, err := store.Open(cfg.DBPath)
	if err != nil {
		return err
	}
	defer st.Close()
	if err := st.SetPassword("", nil); err != nil {
		return err
	}
	fmt.Println("Password removed")
	restarted, err := installer.Restart(update.Executable())
	if err == nil && !restarted {
		fmt.Println("Restart ProDashboard to apply it")
	}
	return err
}

func inDocker() bool { return os.Getenv("PRODASHBOARD_DOCKER") != "" }

// SPDX-License-Identifier: GPL-2.0-only
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"time"
	_ "time/tzdata"
	"unraid-advanced-vm/internal/config"
	"unraid-advanced-vm/internal/fleet"
	"unraid-advanced-vm/internal/host"
	"unraid-advanced-vm/internal/protection"
	"unraid-advanced-vm/internal/server"
	"unraid-advanced-vm/internal/startup"
	"unraid-advanced-vm/internal/storage"
	"unraid-advanced-vm/internal/virt"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "avmd:", err)
		os.Exit(1)
	}
}
func run() error {
	receiveCopy := flag.String("receive-copy", "", "receive backup sets from a paired source host")
	receiveMove := flag.String("receive-move", "", "serve the restricted offline move protocol for a paired source host")
	serveInventory := flag.Bool("serve-inventory", false, "serve the restricted SSH inventory protocol")
	freeze := flag.String("freeze-guard", "", "internal bounded guest filesystem freeze helper")
	instance := flag.String("instance", "", "reviewed running domain ID")
	cfg := flag.String("config", config.BootFile, "settings file")
	runtime := flag.String("runtime", "/run/unraid-advanced-vm", "RAM runtime directory")
	version := flag.Bool("version", false, "print version")
	platformInfo := flag.Bool("platform", false, "print the host platform and service eligibility without writing")
	inspect := flag.Bool("inspect-host", false, "print a read-only compatibility report without identities or paths")
	checkRuntime := flag.Bool("check-runtime", false, "validate RAM runtime without writing")
	defaults := flag.Bool("defaults", false, "print defaults without writing")
	flag.Parse()
	if *version {
		fmt.Println(server.BuildVersion)
		return nil
	}
	if *defaults {
		return json.NewEncoder(os.Stdout).Encode(config.Defaults())
	}
	if *inspect {
		return json.NewEncoder(os.Stdout).Encode(host.Inspect(context.Background(), virt.ExecRunner{}))
	}
	platform := host.DetectPlatform()
	if *platformInfo {
		return json.NewEncoder(os.Stdout).Encode(platform)
	}
	if !platform.ServiceSupported {
		return errors.New(platform.Reason)
	}
	if *receiveCopy != "" {
		if os.Getenv("SSH_ORIGINAL_COMMAND") != fleet.CopyCommand {
			return errors.New("only the backup copy protocol is allowed")
		}
		syscall.Umask(0077)
		s, e := config.Open(config.BootFile)
		if e != nil {
			return e
		}
		settings := s.Get()
		ctx, cancel := context.WithTimeout(context.Background(), 24*time.Hour)
		defer cancel()
		stop := context.AfterFunc(ctx, func() { os.Stdin.Close() })
		defer stop()
		c := protection.Coordinator{MoveHost: host.ID(), BackupDirectory: func() string { return settings.BackupDirectory }, CopyWritable: func() error {
			now, e := config.Open(config.BootFile)
			if e != nil {
				return e
			}
			v := now.Get()
			if !v.Enabled || !v.ReceiveBackupCopies || v.BackupDirectory != settings.BackupDirectory || v.StateDirectory != settings.StateDirectory {
				return errors.New("receiving backup copies is disabled or destination settings changed")
			}
			return nil
		}}
		return c.ServeCopy(ctx, *receiveCopy, os.Stdin, os.Stdout)
	}
	if *receiveMove != "" {
		if os.Getenv("SSH_ORIGINAL_COMMAND") != fleet.MoveCommand {
			return fmt.Errorf("only the restricted offline move command is allowed")
		}
		syscall.Umask(0077)
		s, e := config.Open(config.BootFile)
		if e != nil {
			return e
		}
		settings := s.Get()
		if !settings.Enabled {
			return fmt.Errorf("destination service is disabled")
		}
		v := &virt.Client{Runner: virt.ExecRunner{}}
		ctx, cancel := context.WithTimeout(context.Background(), 24*time.Hour)
		defer cancel()
		stop := context.AfterFunc(ctx, func() { os.Stdin.Close() })
		defer stop()
		reload := func() (config.Settings, error) {
			current, e := config.Open(config.BootFile)
			if e != nil {
				return config.Settings{}, e
			}
			return current.Get(), nil
		}
		c := protection.Coordinator{MoveHost: host.ID(), Virt: v, InstanceDirectory: func() string { return settings.InstanceDirectory }, StartupRules: func() startup.Rules { return settings.StartupRules }, MoveWritable: func(vmID string) error {
			now, e := reload()
			if e != nil || !now.Enabled || !now.AllowChanges || settings.InstanceDirectory != now.InstanceDirectory {
				return fmt.Errorf("destination changes are disabled or settings changed")
			}
			if _, managed := now.StartupRules[vmID]; managed {
				return fmt.Errorf("destination startup policy changed")
			}
			return nil
		}}
		return c.ServeMove(ctx, *receiveMove, os.Stdin, os.Stdout)
	}
	if *serveInventory {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		return fleet.Export(ctx, os.Getenv("SSH_ORIGINAL_COMMAND"), os.Stdout, func(ctx context.Context) (fleet.Snapshot, error) {
			s, e := config.Open(config.BootFile)
			if e != nil || !s.Get().Enabled {
				return fleet.Snapshot{}, fmt.Errorf("inventory service unavailable")
			}
			return fleet.Collect(ctx, &virt.Client{Runner: virt.ExecRunner{}}, host.ID(), platform.Unraid, server.BuildVersion)
		})
	}
	if os.Geteuid() != 0 {
		return fmt.Errorf("the native service requires root")
	}
	if *freeze != "" {
		signal.Ignore(syscall.SIGPIPE) // The coordinator may close stdout before the guard thaws.
		return virt.FreezeGuard(&virt.Client{Runner: virt.ExecRunner{}}, *freeze, *instance, os.Stdin, os.Stdout)
	}
	if *checkRuntime {
		return storage.Runtime(*runtime)
	}
	syscall.Umask(0077)
	if err := storage.Runtime(*runtime); err != nil {
		return err
	}
	if err := os.MkdirAll(*runtime, 0700); err != nil {
		return err
	}
	if err := os.Chmod(*runtime, 0700); err != nil {
		return err
	}
	lock, err := os.OpenFile(filepath.Join(*runtime, "service.lock"), os.O_CREATE|os.O_RDWR, 0600)
	if err != nil {
		return err
	}
	defer lock.Close()
	if err = syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return fmt.Errorf("service already running")
	}
	s, err := config.Open(*cfg)
	if err != nil {
		return err
	}
	ctx, cancel := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer cancel()
	v := &virt.Client{Runner: virt.ExecRunner{}}
	api := server.New(ctx, s, v)
	defer api.Close()
	go api.Collector.Run(ctx)
	go api.RunSchedules(ctx)
	socket := filepath.Join(*runtime, "api.sock")
	if st, e := os.Lstat(socket); e == nil {
		if st.Mode()&os.ModeSocket == 0 {
			return fmt.Errorf("socket path is occupied")
		}
		if e = os.Remove(socket); e != nil {
			return e
		}
	}
	l, err := net.Listen("unix", socket)
	if err != nil {
		return err
	}
	defer l.Close()
	defer os.Remove(socket)
	if err = os.Chmod(socket, 0600); err != nil {
		return err
	}
	httpServer := &http.Server{Handler: api, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 30 * time.Second, WriteTimeout: 45 * time.Second, MaxHeaderBytes: 16 << 10}
	done := make(chan error, 1)
	go func() { done <- httpServer.Serve(l) }()
	select {
	case <-ctx.Done():
		stop, c := context.WithTimeout(context.Background(), 5*time.Second)
		defer c()
		return httpServer.Shutdown(stop)
	case err := <-done:
		if err == http.ErrServerClosed {
			return nil
		}
		return err
	}
}

//go:build windows

package main

import (
	"io"
	"log"
	"os"

	"golang.org/x/sys/windows/svc"
)

func isWindowsService() bool {
	ok, err := svc.IsWindowsService()
	return err == nil && ok
}

type winSvc struct{}

func (winSvc) Execute(args []string, r <-chan svc.ChangeRequest, s chan<- svc.Status) (bool, uint32) {
	s <- svc.Status{State: svc.StartPending}
	cfg := envOr("HEXARCH_CONFIG", cfgFromArgs())
	if f := openServiceLog(cfg); f != nil {
		defer f.Close()
		log.SetOutput(io.MultiWriter(os.Stderr, f))
		log.Printf("HexArch service starting, config %s", cfg)
		defer log.Printf("HexArch service stopped")
	}
	done := make(chan struct{})
	go func() { serve(cfg); close(done) }()
	s <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	for c := range r {
		if c.Cmd == svc.Stop || c.Cmd == svc.Shutdown {
			s <- svc.Status{State: svc.StopPending}
			close(stopCh)
			<-done
			return false, 0
		}
	}
	return false, 0
}

func cfgFromArgs() string {
	for i, a := range os.Args {
		if (a == "--config" || a == "-config") && i+1 < len(os.Args) {
			return os.Args[i+1]
		}
	}
	return `C:\ProgramData\HexArch\config.json`
}

// runAsWindowsService returns true when started by the Service Control Manager.
func runAsWindowsService() bool {
	if !isWindowsService() {
		return false
	}
	svc.Run("HexArch", winSvc{})
	return true
}

//go:build windows

package service

import (
	"golang.org/x/sys/windows/svc"
)

// IsWindowsService reports whether we were started by the SCM.
func IsWindowsService() (bool, error) { return svc.IsWindowsService() }

// RunService executes run under the Windows service control manager.
func RunService(name string, run func(stop <-chan struct{}) error) error {
	return svc.Run(name, &handler{run: run})
}

type handler struct {
	run func(stop <-chan struct{}) error
}

func (h *handler) Execute(_ []string, req <-chan svc.ChangeRequest, status chan<- svc.Status) (bool, uint32) {
	status <- svc.Status{State: svc.StartPending}
	stop := make(chan struct{})
	go func() {
		if err := h.run(stop); err != nil {
			// Exit with a non-zero code so the recovery actions kick in.
			status <- svc.Status{State: svc.Stopped, Win32ExitCode: 1}
		}
	}()
	status <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}
	for {
		select {
		case c := <-req:
			switch c.Cmd {
			case svc.Interrogate:
				status <- c.CurrentStatus
			case svc.Stop, svc.Shutdown:
				status <- svc.Status{State: svc.StopPending}
				close(stop)
				status <- svc.Status{State: svc.Stopped}
				return false, 0
			}
		case <-stop:
			// The daemon exited on its own; report failure so SCM restarts us.
			return false, 1
		}
	}
}

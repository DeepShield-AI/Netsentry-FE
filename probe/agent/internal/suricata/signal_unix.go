package suricata

import "syscall"

// signalUSR2 returns SIGUSR2 for rule reload on Linux/Unix.
func signalUSR2() syscall.Signal {
	return syscall.SIGUSR2
}

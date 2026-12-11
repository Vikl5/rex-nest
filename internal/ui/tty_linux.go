package ui

import "syscall"

// The ioctl requests that read and write terminal settings differ by OS.
const (
	ioctlGetTermios = syscall.TCGETS
	ioctlSetTermios = syscall.TCSETS
)

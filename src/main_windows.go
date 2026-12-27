package main

import "syscall"

func main() {
	runApp()
	// WebView2 teardown can invoke a Windows callback during ExitProcess.
	// Enter through the Go syscall wrapper so that callback has a valid
	// syscall frame. runApp has already released the single-instance lock.
	syscall.ExitProcess(0)
}

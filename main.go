/*
Copyright © 2026 NAME HERE <EMAIL ADDRESS>
*/
package main

import (
	"fmt"
	"os"
	"os/exec"
	"syscall"
)

func main() {
	appName := ""
	rg := ""

	// --name is required
	// --resource-group is required
	cmd := exec.Command(
		"az",
		"webapp",
		"ssh",
		"--name", appName,
		"--resource-group", rg,
	)

	// Give full control to child process
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr

	// Important for signals (Ctrl+C)
	cmd.SysProcAttr = &syscall.SysProcAttr{
		Setpgid: true,
	}

	err := cmd.Run()
	if err != nil {
		fmt.Println("Something went wrong", err)
	}

	// cmd.Execute()
}

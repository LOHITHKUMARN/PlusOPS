//go:build windows

package main

import (
	"os/exec"
	"os/user"
)

func restrictFilePermissions(path string) error {
	u, err := user.Current()
	if err != nil || u.Username == "" {
		return err
	}
	cmd := exec.Command("icacls", path, "/inheritance:r", "/grant:r", u.Username+":(F)")
	return cmd.Run()
}

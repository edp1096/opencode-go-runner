//go:build linux || darwin

package main

import "os"

func linkSkill(target, link string) error { return os.Symlink(target, link) }

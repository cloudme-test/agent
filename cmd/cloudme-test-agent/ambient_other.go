//go:build !linux

package main

func keepNetRawAcrossExec() error { return nil }

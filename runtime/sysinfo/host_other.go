//go:build !darwin

package sysinfo

const hostHas = false

func hostLoad1() float64     { return 0 }
func hostMemory() (_, _ int) { return 0, 0 }
func hostCPUModel() string   { return "" }

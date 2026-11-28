//go:build (!amd64 && !arm64 && !riscv64) || noasm

package mpeg4

func dspInit() {}

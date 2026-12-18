package secretprofile

import (
	"errors"
	"testing"
)

func TestProfileGate(t *testing.T) {
	for _, arch := range []string{"amd64", "arm64"} {
		p := Profile{OS: "linux", Architecture: arch, AES: true, PolynomialMultiply: true, DIT: true}
		if err := validate(p, ""); err != nil {
			t.Fatal(err)
		}
		cases := []Profile{p, p, p, p, p, p}
		cases[0].AES = false
		cases[1].PolynomialMultiply = false
		cases[2].PureGo = true
		cases[3].OS = "windows"
		cases[4].Architecture = "wasm"
		cases[5].Architecture = "arm64"
		cases[5].DIT = false
		for _, bad := range cases {
			if !errors.Is(validate(bad, ""), ErrUnsupported) {
				t.Fatalf("invalid profile accepted: %+v", bad)
			}
		}
		for _, flags := range []string{"cpu.all=off", "cpu.aes=off", "cpu.pmull=off", "cpu.pclmulqdq=off", "cpu.dit=off", "gctrace=1,cpu.aes=off"} {
			if !errors.Is(validate(p, flags), ErrUnsupported) {
				t.Fatal("disabled acceleration accepted")
			}
		}
	}
}

func TestCurrentProfile(t *testing.T) {
	t.Logf("observed native profile: %+v", Current())
	if pureGo {
		if !errors.Is(Check(), ErrUnsupported) {
			t.Fatal("purego accepted")
		}
		return
	}
	if err := Check(); err != nil {
		t.Skipf("host cannot execute native secret tests: %v", err)
	}
}

func TestCheckRejectsDisabledAcceleration(t *testing.T) {
	for _, setting := range []string{"cpu.aes=off", "cpu.all=off"} {
		t.Setenv("GODEBUG", setting)
		if !errors.Is(Check(), ErrUnsupported) {
			t.Fatalf("Check accepted %s", setting)
		}
	}
}

func TestWalletHardwareDoesNotWidenNativeProfile(t *testing.T) {
	for _, os := range []string{"android", "ios"} {
		p := Profile{OS: os, Architecture: "arm64", AES: true, PolynomialMultiply: true, DIT: true}
		if validate(p, "") == nil || validateMobile(p, "") != nil {
			t.Fatalf("wallet role not isolated for %s", os)
		}
		for _, change := range []func(*Profile){
			func(p *Profile) { p.OS = "js" }, func(p *Profile) { p.Architecture = "amd64" },
			func(p *Profile) { p.PureGo = true }, func(p *Profile) { p.AES = false },
			func(p *Profile) { p.PolynomialMultiply = false }, func(p *Profile) { p.DIT = false },
		} {
			bad := p
			change(&bad)
			if validateMobile(bad, "") == nil {
				t.Fatal("unsupported mobile profile accepted")
			}
		}
		for _, flag := range []string{"cpu.all=off", "cpu.pmull=off", "cpu.dit=off", "cpu.aes=off"} {
			if validateMobile(p, flag) == nil {
				t.Fatal("disabled acceleration accepted")
			}
		}
	}
}

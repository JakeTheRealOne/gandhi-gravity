package daemon

import (
	"errors"
	"reflect"
	"testing"
)

func fakeLookup(available map[string]string) func(string) (string, error) {
	return func(name string) (string, error) {
		if p, ok := available[name]; ok {
			return p, nil
		}
		return "", errors.New("not found")
	}
}

func TestResolveShellAuto(t *testing.T) {
	win := fakeLookup(map[string]string{
		"pwsh.exe":       `C:\Program Files\PowerShell\7\pwsh.exe`,
		"powershell.exe": `C:\Windows\System32\WindowsPowerShell\v1.0\powershell.exe`,
		"cmd.exe":        `C:\Windows\System32\cmd.exe`,
	})
	spec, err := ResolveShell("auto", ShellResolverOptions{GOOS: "windows", LookPath: win})
	if err != nil || spec.Name != "pwsh" {
		t.Fatalf("windows auto = %+v, %v", spec, err)
	}
	if !reflect.DeepEqual(spec.CommandArgs("echo hi"), []string{"-NoProfile", "-NonInteractive", "-Command", "echo hi"}) {
		t.Fatalf("pwsh args = %v", spec.CommandArgs("echo hi"))
	}

	winNoPwsh := fakeLookup(map[string]string{
		"powershell.exe": `C:\powershell.exe`,
		"cmd.exe":        `C:\cmd.exe`,
	})
	spec, err = ResolveShell("auto", ShellResolverOptions{GOOS: "windows", LookPath: winNoPwsh})
	if err != nil || spec.Name != "powershell" {
		t.Fatalf("windows auto fallback = %+v, %v", spec, err)
	}
	winCmd := fakeLookup(map[string]string{"cmd.exe": `C:\cmd.exe`})
	spec, err = ResolveShell("auto", ShellResolverOptions{GOOS: "windows", LookPath: winCmd})
	if err != nil || spec.Name != "cmd" || !reflect.DeepEqual(spec.Args, []string{"/d", "/s", "/c"}) {
		t.Fatalf("windows cmd = %+v, %v", spec, err)
	}
	if _, err := ResolveShell("auto", ShellResolverOptions{GOOS: "windows", LookPath: fakeLookup(nil)}); err == nil {
		t.Fatal("expected no-shell error")
	}

	nix := fakeLookup(map[string]string{"bash": "/bin/bash", "zsh": "/bin/zsh", "sh": "/bin/sh"})
	spec, err = ResolveShell("", ShellResolverOptions{GOOS: "linux", LookPath: nix})
	if err != nil || spec.Name != "bash" || spec.Path != "/bin/bash" || !reflect.DeepEqual(spec.Args, []string{"-c"}) {
		t.Fatalf("linux auto = %+v, %v", spec, err)
	}
	nixZsh := fakeLookup(map[string]string{"zsh": "/bin/zsh", "sh": "/bin/sh"})
	spec, err = ResolveShell("auto", ShellResolverOptions{GOOS: "darwin", LookPath: nixZsh})
	if err != nil || spec.Name != "zsh" {
		t.Fatalf("darwin auto = %+v, %v", spec, err)
	}
	nixSh := fakeLookup(map[string]string{"sh": "/bin/sh"})
	spec, err = ResolveShell("auto", ShellResolverOptions{GOOS: "linux", LookPath: nixSh})
	if err != nil || spec.Name != "sh" {
		t.Fatalf("linux sh = %+v, %v", spec, err)
	}
	if _, err := ResolveShell("auto", ShellResolverOptions{GOOS: "linux", LookPath: fakeLookup(nil)}); err == nil {
		t.Fatal("expected no-shell error")
	}
}

func TestResolveShellNamedAndCustom(t *testing.T) {
	all := fakeLookup(map[string]string{
		"pwsh": "/usr/bin/pwsh", "bash": "/bin/bash", "zsh": "/bin/zsh", "sh": "/bin/sh",
		"powershell": "/opt/powershell", "cmd": "/opt/cmd", "wsl": "/usr/bin/wsl",
		`C:\Tools\powershell.exe`: `C:\Tools\powershell.exe`,
		"/opt/mysh":               "/opt/mysh",
	})
	cases := []struct {
		pref string
		goos string
		name string
		args []string
	}{
		{"pwsh", "linux", "pwsh", []string{"-NoProfile", "-NonInteractive", "-Command"}},
		{"powershell", "windows", "powershell", []string{"-NoProfile", "-NonInteractive", "-Command"}},
		{"cmd", "windows", "cmd", []string{"/d", "/s", "/c"}},
		{"wsl", "windows", "wsl", []string{"--", "sh", "-c"}},
		{"bash", "linux", "bash", []string{"-c"}},
		{"zsh", "linux", "zsh", []string{"-c"}},
		{"sh", "linux", "sh", []string{"-c"}},
		{"PWSh", "windows", "pwsh", []string{"-NoProfile", "-NonInteractive", "-Command"}},
		{`C:\Tools\powershell.exe`, "windows", "powershell", []string{"-NoProfile", "-NonInteractive", "-Command"}},
		{"/opt/mysh", "linux", "mysh", []string{"-c"}},
	}
	for _, tc := range cases {
		spec, err := ResolveShell(tc.pref, ShellResolverOptions{GOOS: tc.goos, LookPath: all})
		if err != nil {
			t.Fatalf("ResolveShell(%q, %s): %v", tc.pref, tc.goos, err)
		}
		if spec.Name != tc.name || !reflect.DeepEqual(spec.Args, tc.args) {
			t.Fatalf("ResolveShell(%q) = %+v, want name=%q args=%v", tc.pref, spec, tc.name, tc.args)
		}
		if got := spec.CommandArgs("echo hi"); len(got) != len(tc.args)+1 || got[len(got)-1] != "echo hi" {
			t.Fatalf("CommandArgs = %v", got)
		}
	}

	// Platform restrictions.
	for _, pref := range []string{"powershell", "cmd", "wsl"} {
		if _, err := ResolveShell(pref, ShellResolverOptions{GOOS: "linux", LookPath: all}); !errors.Is(err, ErrInvalidInput) {
			t.Fatalf("%s on linux err = %v", pref, err)
		}
	}
	// Missing named shell.
	if _, err := ResolveShell("bash", ShellResolverOptions{GOOS: "linux", LookPath: fakeLookup(nil)}); err == nil {
		t.Fatal("expected missing bash error")
	}
	// Unsupported alias.
	if _, err := ResolveShell("fish", ShellResolverOptions{GOOS: "linux", LookPath: all}); !errors.Is(err, ErrInvalidInput) {
		t.Fatalf("unsupported shell err = %v", err)
	}
	// Missing custom path.
	if _, err := ResolveShell("./nope-shell", ShellResolverOptions{GOOS: "linux", LookPath: fakeLookup(nil)}); err == nil {
		t.Fatal("expected missing custom shell error")
	}
}

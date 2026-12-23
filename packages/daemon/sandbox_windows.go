//go:build windows

package daemon

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	userenvDLL                        = windows.NewLazySystemDLL("userenv.dll")
	procCreateAppContainerProfile     = userenvDLL.NewProc("CreateAppContainerProfile")
	procDeriveAppContainerSidFromName = userenvDLL.NewProc("DeriveAppContainerSidFromAppContainerName")
)

const (
	procThreadAttributeSecurityCapabilities = 0x00020009
	appContainerMinBuild                    = 26100              // Windows 11 24H2
	hrErrorAlreadyExists                    = int32(-2147024713) // 0x800700B7
	seGroupEnabled                          = 0x00000004
)

type securityCapabilities struct {
	AppContainerSid *windows.SID
	Capabilities    *windows.SIDAndAttributes
	CapabilityCount uint32
	Reserved        uint32
}

type windowsSandbox struct {
	workspace     string
	homeDir       string
	tempDir       string
	extraDirs     []string
	containerName string
	sid           *windows.SID
	internetSID   *windows.SID

	mu     sync.Mutex
	masked map[string]bool
}

func newPlatformSandbox(s *Sandbox, look func(string) (string, error)) (sandboxPlatform, error) {
	_ = look
	ver := windows.RtlGetVersion()
	if ver.BuildNumber < appContainerMinBuild {
		return nil, fmt.Errorf("%w: Windows AppContainer sandbox requires Windows 11 24H2 (build %d+), found build %d",
			ErrSandboxUnavailable, appContainerMinBuild, ver.BuildNumber)
	}
	hidden, err := sensitivePathsForRoots(s.workspace, s.homeDir, s.extraDirs)
	if err != nil {
		return nil, err
	}
	name := containerNameForWorkspace(s.workspace)
	internetSID, err := internetClientSID()
	if err != nil {
		return nil, err
	}
	sid, err := ensureAppContainerSID(name, internetSID)
	if err != nil {
		_ = windows.FreeSid(internetSID)
		return nil, err
	}
	p := &windowsSandbox{
		workspace:     s.workspace,
		homeDir:       s.homeDir,
		tempDir:       s.tempDir,
		extraDirs:     append([]string(nil), s.extraDirs...),
		containerName: name,
		sid:           sid,
		internetSID:   internetSID,
		masked:        map[string]bool{},
	}
	if err := p.grantAccess(hidden); err != nil {
		_ = windows.FreeSid(internetSID)
		_ = windows.FreeSid(sid)
		return nil, err
	}
	return p, nil
}

func containerNameForWorkspace(workspace string) string {
	key := strings.ToLower(filepath.Clean(workspace))
	sum := sha256.Sum256([]byte(key))
	return "gandhi-gravity.sandbox." + hex.EncodeToString(sum[:8])
}

func ensureAppContainerSID(name string, internetSID *windows.SID) (*windows.SID, error) {
	namePtr, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid container name", ErrSandboxUnavailable)
	}
	display, _ := windows.UTF16PtrFromString("Gandhi Gravity Sandbox")
	desc, _ := windows.UTF16PtrFromString("Gandhi Gravity sandboxed command execution")
	// Capabilities are registered on the container profile (passing them again
	// via SECURITY_CAPABILITIES at CreateProcess fails with ERROR_INVALID_PARAMETER
	// on Windows 11 24H2+); internetClient keeps outbound network available.
	cap := windows.SIDAndAttributes{Sid: internetSID, Attributes: seGroupEnabled}
	var sid *windows.SID
	r1, _, _ := procCreateAppContainerProfile.Call(
		uintptr(unsafe.Pointer(namePtr)),
		uintptr(unsafe.Pointer(display)),
		uintptr(unsafe.Pointer(desc)),
		uintptr(unsafe.Pointer(&cap)), 1,
		uintptr(unsafe.Pointer(&sid)),
	)
	runtime.KeepAlive(cap)
	if hr := int32(r1); hr < 0 {
		if hr == hrErrorAlreadyExists {
			r2, _, _ := procDeriveAppContainerSidFromName.Call(
				uintptr(unsafe.Pointer(namePtr)),
				uintptr(unsafe.Pointer(&sid)),
			)
			if hr2 := int32(r2); hr2 < 0 {
				return nil, fmt.Errorf("%w: derive AppContainer SID failed (HRESULT 0x%08x)", ErrSandboxUnavailable, uint32(hr2))
			}
		} else {
			return nil, fmt.Errorf("%w: create AppContainer profile failed (HRESULT 0x%08x)", ErrSandboxUnavailable, uint32(hr))
		}
	}
	if sid == nil {
		return nil, fmt.Errorf("%w: AppContainer profile returned no SID", ErrSandboxUnavailable)
	}
	return sid, nil
}

func internetClientSID() (*windows.SID, error) {
	// S-1-15-3-1 (internetClient capability SID). S-1-15-2-* are package group
	// SIDs such as ALL APPLICATION PACKAGES and are not capabilities.
	auth := windows.SidIdentifierAuthority{Value: [6]byte{0, 0, 0, 0, 0, 15}}
	var sid *windows.SID
	if err := windows.AllocateAndInitializeSid(&auth, 2, 3, 1, 0, 0, 0, 0, 0, 0, &sid); err != nil {
		return nil, fmt.Errorf("%w: internetClient capability SID: %v", ErrSandboxUnavailable, err)
	}
	return sid, nil
}

func (p *windowsSandbox) kind() string { return "appcontainer" }

func (p *windowsSandbox) close() error {
	var errs []error
	if p.sid != nil {
		errs = append(errs, windows.FreeSid(p.sid))
	}
	if p.internetSID != nil {
		errs = append(errs, windows.FreeSid(p.internetSID))
	}
	return errors.Join(errs...)
}

// grantAccess uses icacls to grant the container SID access to the workspace
// and temp dir, then strips that SID (and ALL APPLICATION PACKAGES) from
// masked secret paths. Explicit deny ACEs for the package SID are not honored
// by AppContainer access checks, so the sensitive entries get a protected DACL
// with the container allow ACE removed instead.
// shortcut: recursive icacls ACL edits run once per Sandbox creation and persist on disk until reverted.
func (p *windowsSandbox) grantAccess(hidden []sensitivePath) error {
	sid := "*" + p.sid.String()
	if err := runIcacls(p.workspace, "/grant", sid+":(OI)(CI)F", "/T", "/Q"); err != nil {
		return fmt.Errorf("daemon: grant sandbox workspace access: %w", err)
	}
	for _, extra := range p.extraDirs {
		if err := runIcacls(extra, "/grant", sid+":(OI)(CI)F", "/T", "/Q"); err != nil {
			return fmt.Errorf("daemon: grant sandbox extra directory access: %w", err)
		}
	}
	return p.maskHidden(hidden)
}

// maskHidden strips the container SID (and ALL APPLICATION PACKAGES) from
// sensitive paths inside the granted workspace. Paths outside the workspace are
// unreachable by the container and are left untouched.
func (p *windowsSandbox) maskHidden(hidden []sensitivePath) error {
	sid := "*" + p.sid.String()
	const allApplicationPackages = "*S-1-15-2-1"
	for _, h := range hidden {
		if !pathUnderAnyRoot(p.workspace, p.extraDirs, h.Path) {
			continue
		}
		key := strings.ToLower(filepath.Clean(h.Path))
		if p.masked[key] {
			continue
		}
		args := []string{h.Path}
		if h.IsDir {
			if err := runIcacls(h.Path, "/inheritance:d", "/T", "/Q"); err != nil {
				return fmt.Errorf("daemon: mask sandbox secret path: %w", err)
			}
			args = append(args, "/T")
		} else {
			if err := runIcacls(h.Path, "/inheritance:d", "/Q"); err != nil {
				return fmt.Errorf("daemon: mask sandbox secret path: %w", err)
			}
		}
		for _, principal := range []string{sid, allApplicationPackages} {
			removeArgs := append(append([]string{}, args...), "/remove", principal, "/Q")
			if err := runIcacls(removeArgs...); err != nil {
				return fmt.Errorf("daemon: mask sandbox secret path: %w", err)
			}
		}
		p.masked[key] = true
	}
	return nil
}

// ensureMasked recomputes sensitive paths before each command so files such as
// .env created after Sandbox initialization are masked too.
func (p *windowsSandbox) ensureMasked() error {
	hidden, err := sensitivePathsForRoots(p.workspace, p.homeDir, p.extraDirs)
	if err != nil {
		return err
	}
	return p.maskHidden(hidden)
}

func pathUnderAnyRoot(workspace string, extra []string, target string) bool {
	if pathUnderWorkspace(workspace, target) {
		return true
	}
	for _, extraDir := range extra {
		if pathUnderWorkspace(extraDir, target) {
			return true
		}
	}
	return false
}

func pathUnderWorkspace(workspace, target string) bool {
	rel, err := filepath.Rel(strings.ToLower(workspace), strings.ToLower(filepath.Clean(target)))
	if err != nil {
		return false
	}
	return rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}

func runIcacls(args ...string) error {
	sysDir, err := windows.GetSystemDirectory()
	if err != nil {
		return fmt.Errorf("resolve System32 directory: %w", err)
	}
	cmd := exec.Command(filepath.Join(sysDir, "icacls.exe"), args...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("icacls %s: %v: %s", strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return nil
}

func (p *windowsSandbox) run(ctx context.Context, req sandboxRunRequest) (int, bool, error) {
	if strings.TrimSpace(req.Shell.Path) == "" {
		return -1, false, fmt.Errorf("%w: shell path is required", ErrInvalidInput)
	}
	p.mu.Lock()
	maskErr := p.ensureMasked()
	p.mu.Unlock()
	if maskErr != nil {
		return -1, false, maskErr
	}
	cmdLineStr := windows.ComposeCommandLine(append([]string{req.Shell.Path}, req.Shell.CommandArgs(req.Command)...))
	cmdLine, err := windows.UTF16FromString(cmdLineStr)
	if err != nil {
		return -1, false, fmt.Errorf("%w: invalid command line", ErrInvalidInput)
	}
	appName, err := windows.UTF16PtrFromString(req.Shell.Path)
	if err != nil {
		return -1, false, fmt.Errorf("%w: invalid shell path", ErrInvalidInput)
	}
	cwdPtr, err := windows.UTF16PtrFromString(req.Cwd)
	if err != nil {
		return -1, false, fmt.Errorf("%w: invalid working directory", ErrInvalidInput)
	}
	envBlock, err := makeEnvBlock(sandboxEnv(req.Env, p.tempDir))
	if err != nil {
		return -1, false, err
	}

	stdinFile, err := os.Open(os.DevNull)
	if err != nil {
		return -1, false, fmt.Errorf("daemon: sandbox stdin: %w", err)
	}
	defer stdinFile.Close()
	stdoutR, stdoutW, err := os.Pipe()
	if err != nil {
		return -1, false, fmt.Errorf("daemon: sandbox stdout pipe: %w", err)
	}
	defer stdoutR.Close()
	stderrR, stderrW, err := os.Pipe()
	if err != nil {
		stdoutW.Close()
		return -1, false, fmt.Errorf("daemon: sandbox stderr pipe: %w", err)
	}
	defer stderrR.Close()

	handles := []windows.Handle{
		windows.Handle(stdinFile.Fd()),
		windows.Handle(stdoutW.Fd()),
		windows.Handle(stderrW.Fd()),
	}
	for _, h := range handles {
		if err := windows.SetHandleInformation(h, windows.HANDLE_FLAG_INHERIT, windows.HANDLE_FLAG_INHERIT); err != nil {
			stdoutW.Close()
			stderrW.Close()
			return -1, false, fmt.Errorf("daemon: sandbox inherit handle: %w", err)
		}
	}

	attrList, err := windows.NewProcThreadAttributeList(2)
	if err != nil {
		stdoutW.Close()
		stderrW.Close()
		return -1, false, fmt.Errorf("daemon: sandbox attribute list: %w", err)
	}
	defer attrList.Delete()
	secCaps := securityCapabilities{
		AppContainerSid: p.sid,
	}
	if err := attrList.Update(procThreadAttributeSecurityCapabilities, unsafe.Pointer(&secCaps), unsafe.Sizeof(secCaps)); err != nil {
		stdoutW.Close()
		stderrW.Close()
		return -1, false, fmt.Errorf("daemon: sandbox security capabilities: %w", err)
	}
	if err := attrList.Update(windows.PROC_THREAD_ATTRIBUTE_HANDLE_LIST, unsafe.Pointer(&handles[0]), uintptr(len(handles))*unsafe.Sizeof(handles[0])); err != nil {
		stdoutW.Close()
		stderrW.Close()
		return -1, false, fmt.Errorf("daemon: sandbox handle list: %w", err)
	}
	si := &windows.StartupInfoEx{
		StartupInfo:             windows.StartupInfo{Cb: uint32(unsafe.Sizeof(windows.StartupInfoEx{}))},
		ProcThreadAttributeList: attrList.List(),
	}
	si.Flags = windows.STARTF_USESTDHANDLES
	si.StdInput = handles[0]
	si.StdOutput = handles[1]
	si.StdErr = handles[2]

	pi := new(windows.ProcessInformation)
	flags := uint32(windows.CREATE_UNICODE_ENVIRONMENT | windows.EXTENDED_STARTUPINFO_PRESENT | windows.CREATE_NO_WINDOW)
	if err := windows.CreateProcess(appName, &cmdLine[0], nil, nil, true, flags, &envBlock[0], cwdPtr, &si.StartupInfo, pi); err != nil {
		stdoutW.Close()
		stderrW.Close()
		return -1, false, fmt.Errorf("daemon: sandbox start failed: %w", err)
	}
	job := attachJobToHandle(pi.Process)
	_ = windows.CloseHandle(pi.Thread)
	_ = stdoutW.Close()
	_ = stderrW.Close()
	_ = stdinFile.Close()

	var wg sync.WaitGroup
	wg.Add(2)
	outWriter := req.Stdout
	if outWriter == nil {
		outWriter = io.Discard
	}
	errWriter := req.Stderr
	if errWriter == nil {
		errWriter = io.Discard
	}
	go func() {
		defer wg.Done()
		_, _ = io.Copy(outWriter, stdoutR)
		_ = stdoutR.Close()
	}()
	go func() {
		defer wg.Done()
		_, _ = io.Copy(errWriter, stderrR)
		_ = stderrR.Close()
	}()

	waitDone := make(chan struct{})
	go func() {
		_, _ = windows.WaitForSingleObject(pi.Process, windows.INFINITE)
		close(waitDone)
	}()
	timedOut := false
	canceled := false
	select {
	case <-waitDone:
	case <-ctx.Done():
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			timedOut = true
		} else {
			canceled = true
		}
		if job != 0 {
			_ = windows.TerminateJobObject(job, 1)
		} else {
			_ = windows.TerminateProcess(pi.Process, 1)
		}
		<-waitDone
	}
	var exitCode uint32
	err = windows.GetExitCodeProcess(pi.Process, &exitCode)
	if job != 0 {
		_ = windows.CloseHandle(job)
	}
	_ = windows.CloseHandle(pi.Process)
	wg.Wait()
	runtime.KeepAlive(cmdLine)
	runtime.KeepAlive(envBlock)
	runtime.KeepAlive(handles)
	runtime.KeepAlive(secCaps)
	runtime.KeepAlive(si)
	runtime.KeepAlive(attrList)
	if err != nil {
		return -1, false, fmt.Errorf("daemon: sandbox exit code: %w", err)
	}
	if canceled {
		return -1, false, ctx.Err()
	}
	if timedOut {
		return -1, true, nil
	}
	return int(exitCode), false, nil
}

func makeEnvBlock(env []string) ([]uint16, error) {
	seen := map[string]bool{}
	entries := make([]string, 0, len(env))
	for _, kv := range env {
		key, _, ok := strings.Cut(kv, "=")
		if !ok || key == "" {
			continue
		}
		upper := strings.ToUpper(key)
		if seen[upper] {
			continue
		}
		seen[upper] = true
		if strings.ContainsRune(kv, 0) {
			return nil, fmt.Errorf("%w: invalid environment entry", ErrInvalidInput)
		}
		entries = append(entries, kv)
	}
	// CreateProcess requires the environment block to be sorted
	// case-insensitively by name.
	sort.Slice(entries, func(i, j int) bool {
		ki, _, _ := strings.Cut(entries[i], "=")
		kj, _, _ := strings.Cut(entries[j], "=")
		return strings.ToUpper(ki) < strings.ToUpper(kj)
	})
	var buf []uint16
	for _, kv := range entries {
		buf = append(buf, utf16.Encode([]rune(kv))...)
		buf = append(buf, 0)
	}
	if len(buf) == 0 {
		buf = append(buf, 0)
	}
	buf = append(buf, 0)
	return buf, nil
}

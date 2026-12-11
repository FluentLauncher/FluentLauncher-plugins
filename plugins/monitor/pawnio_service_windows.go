//go:build windows

package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/svc"
	"golang.org/x/sys/windows/svc/mgr"
)

const (
	sensorServiceName        = "FluentLauncherMonitorSensor"
	sensorServiceDisplayName = "FluentLauncher CPU Sensor Service"
	sensorServiceDesc        = "Reads CPU package temperature and power via PawnIO and publishes read-only telemetry to FluentLauncher Monitor."
	seeMaskNoCloseProcess    = 0x00000040
	errCodeCancelled         = 1223
)

var (
	advapi32Mod = windows.NewLazySystemDLL("advapi32.dll")

	procShellExecuteExW          = shell32Mod.NewProc("ShellExecuteExW")
	procCreateFileMappingW       = kernel32Mod.NewProc("CreateFileMappingW")
	procConvertStringSDToSDW     = advapi32Mod.NewProc("ConvertStringSecurityDescriptorToSecurityDescriptorW")
	procLocalFree                = kernel32Mod.NewProc("LocalFree")
	errUACCancelled              = errors.New("已取消管理员授权")
)

type shellExecuteInfoW struct {
	CBSize       uint32
	FMask        uint32
	HWnd         uintptr
	LpVerb       *uint16
	LpFile       *uint16
	LpParameters *uint16
	LpDirectory  *uint16
	NShow        int32
	HInstApp     uintptr
	LpIDList     uintptr
	LpClass      *uint16
	HkeyClass    uintptr
	DwHotKey     uint32
	HIcon        uintptr
	HProcess     windows.Handle
}

type securityAttributes struct {
	Length             uint32
	SecurityDescriptor uintptr
	InheritHandle      uint32
}

func sensorInstallDir() string {
	pf := os.Getenv("ProgramFiles")
	if pf == "" {
		pf = `C:\Program Files`
	}
	return filepath.Join(pf, "FluentLauncherMonitor")
}

func sensorInstallExePath() string {
	return filepath.Join(sensorInstallDir(), "monitor-sensor.exe")
}

func isSensorServiceRunning() bool {
	return readPawnIOSharedMemory(time.Now()).Fresh
}

// launchElevatedSelf triggers a Windows UAC prompt to execute this binary with the given flag.
func launchElevatedSelf(arg string) error {
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	verb, _ := windows.UTF16PtrFromString("runas")
	file, _ := windows.UTF16PtrFromString(exe)
	params, _ := windows.UTF16PtrFromString(arg)
	dir, _ := windows.UTF16PtrFromString(filepath.Dir(exe))

	sei := shellExecuteInfoW{
		CBSize:       uint32(unsafe.Sizeof(shellExecuteInfoW{})),
		FMask:        seeMaskNoCloseProcess,
		LpVerb:       verb,
		LpFile:       file,
		LpParameters: params,
		LpDirectory:  dir,
		NShow:        swHide,
	}
	r0, _, callErr := procShellExecuteExW.Call(uintptr(unsafe.Pointer(&sei)))
	if r0 == 0 {
		if errno, ok := callErr.(windows.Errno); ok && errno == errCodeCancelled {
			return errUACCancelled
		}
		return fmt.Errorf("无法请求管理员权限：%v", callErr)
	}
	if sei.HProcess != 0 {
		defer windows.CloseHandle(sei.HProcess)
		_, _ = windows.WaitForSingleObject(sei.HProcess, 90_000)
		var exitCode uint32
		if err := windows.GetExitCodeProcess(sei.HProcess, &exitCode); err == nil && exitCode != 0 {
			return fmt.Errorf("安装程序返回错误码 %d", exitCode)
		}
	}
	return nil
}

// runElevatedInstall installs PawnIO driver + lightweight read-only CPU sensor service.
func runElevatedInstall() error {
	if err := verifyEmbeddedPawnIOSetup(); err != nil {
		return err
	}

	// 1. Extract and silently install PawnIO signed driver.
	tmpDir, err := os.MkdirTemp("", "fl-pawnio-*")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmpDir)

	setupPath := filepath.Join(tmpDir, "PawnIO_setup.exe")
	if err := os.WriteFile(setupPath, embeddedPawnIOSetup, 0700); err != nil {
		return err
	}
	cmd := exec.Command(setupPath, "-install", "-silent")
	if out, err := cmd.CombinedOutput(); err != nil && !isPawnIOInstalled() {
		return fmt.Errorf("PawnIO 驱动安装失败：%w (%s)", err, string(out))
	}

	// 2. Stop existing sensor service (if any) before replacing the installed binary.
	m, err := mgr.Connect()
	if err != nil {
		return fmt.Errorf("连接服务管理器失败：%w", err)
	}
	defer m.Disconnect()

	stopAndDeleteService(m, sensorServiceName)

	// 3. Copy self into admin-protected %ProgramFiles%\FluentLauncherMonitor\monitor-sensor.exe
	// so the service never locks the user's plugin directory during future plugin updates.
	selfExe, err := os.Executable()
	if err != nil {
		return err
	}
	dstDir := sensorInstallDir()
	if err := os.MkdirAll(dstDir, 0755); err != nil {
		return err
	}
	dstExe := sensorInstallExePath()
	if err := copyFileAtomic(selfExe, dstExe); err != nil {
		return fmt.Errorf("复制传感器服务程序失败：%w", err)
	}

	// 4. Register and start the LocalSystem auto-start service.
	s, err := m.CreateService(sensorServiceName, dstExe, mgr.Config{
		DisplayName: sensorServiceDisplayName,
		Description: sensorServiceDesc,
		StartType:   mgr.StartAutomatic,
	}, "--sensor-service")
	if err != nil {
		return fmt.Errorf("注册传感器服务失败：%w", err)
	}
	defer s.Close()

	if err := s.Start(); err != nil {
		return fmt.Errorf("启动传感器服务失败：%w", err)
	}
	return nil
}

// runElevatedUninstall stops and deletes the sensor service, removes its installed binary, and uninstalls PawnIO.
func runElevatedUninstall() error {
	if m, err := mgr.Connect(); err == nil {
		stopAndDeleteService(m, sensorServiceName)
		_ = m.Disconnect()
	}
	_ = os.RemoveAll(sensorInstallDir())

	if err := verifyEmbeddedPawnIOSetup(); err == nil {
		if tmpDir, err := os.MkdirTemp("", "fl-pawnio-*"); err == nil {
			defer os.RemoveAll(tmpDir)
			setupPath := filepath.Join(tmpDir, "PawnIO_setup.exe")
			if os.WriteFile(setupPath, embeddedPawnIOSetup, 0700) == nil {
				_ = exec.Command(setupPath, "-uninstall", "-silent").Run()
			}
		}
	}
	return nil
}

func stopAndDeleteService(m *mgr.Mgr, name string) {
	s, err := m.OpenService(name)
	if err != nil {
		return
	}
	defer s.Close()
	_, _ = s.Control(svc.Stop)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		st, err := s.Query()
		if err != nil || st.State == svc.Stopped {
			break
		}
		time.Sleep(150 * time.Millisecond)
	}
	_ = s.Delete()
	// Give SCM a moment to complete deletion before CreateService.
	time.Sleep(250 * time.Millisecond)
}

func copyFileAtomic(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".tmp"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0755)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	_ = os.Remove(dst)
	return os.Rename(tmp, dst)
}

// sensorService implements svc.Handler for the lightweight LocalSystem CPU telemetry publisher.
type sensorService struct{}

func runSensorService() error {
	return svc.Run(sensorServiceName, &sensorService{})
}

func (s *sensorService) Execute(args []string, r <-chan svc.ChangeRequest, status chan<- svc.Status) (bool, uint32) {
	status <- svc.Status{State: svc.StartPending}

	hMap, viewPtr, err := createReadOnlySensorShm()
	if err != nil {
		return false, 1
	}
	defer func() {
		_, _, _ = procUnmapViewOfFile.Call(viewPtr)
		_ = windows.CloseHandle(hMap)
	}()

	buf := unsafe.Slice((*byte)(unsafe.Add(nil, viewPtr)), sensorShmSize)
	var reader *pawnIOReader
	defer func() {
		if reader != nil {
			reader.close()
		}
	}()

	status <- svc.Status{State: svc.Running, Accepts: svc.AcceptStop | svc.AcceptShutdown}

	ticker := time.NewTicker(1 * time.Second)
	defer ticker.Stop()

	sampleOnce := func() {
		if reader == nil {
			r0, err := newPawnIOReader()
			if err != nil {
				return
			}
			reader = r0
		}
		now := time.Now()
		tempC, hasTemp, powerW, hasPower := reader.sample(now)
		encodeSensorShm(buf, now, tempC, hasTemp, powerW, hasPower, reader.vendor)
	}
	sampleOnce()

	for {
		select {
		case <-ticker.C:
			sampleOnce()
		case req := <-r:
			switch req.Cmd {
			case svc.Interrogate:
				status <- req.CurrentStatus
			case svc.Stop, svc.Shutdown:
				status <- svc.Status{State: svc.StopPending}
				clear(buf)
				return false, 0
			}
		}
	}
}

func createReadOnlySensorShm() (windows.Handle, uintptr, error) {
	// SYSTEM & Administrators: full access; Authenticated Users: read-only.
	sddl, err := windows.UTF16PtrFromString("D:(A;;GA;;;SY)(A;;GA;;;BA)(A;;GR;;;AU)")
	if err != nil {
		return 0, 0, err
	}
	var sd uintptr
	r0, _, err := procConvertStringSDToSDW.Call(uintptr(unsafe.Pointer(sddl)), 1, uintptr(unsafe.Pointer(&sd)), 0)
	if r0 == 0 || sd == 0 {
		return 0, 0, fmt.Errorf("ConvertStringSecurityDescriptorToSecurityDescriptorW failed: %v", err)
	}
	defer procLocalFree.Call(sd)

	sa := securityAttributes{
		Length:             uint32(unsafe.Sizeof(securityAttributes{})),
		SecurityDescriptor: sd,
	}
	namePtr, err := windows.UTF16PtrFromString(sensorShmName)
	if err != nil {
		return 0, 0, err
	}
	h, _, callErr := procCreateFileMappingW.Call(
		uintptr(windows.InvalidHandle),
		uintptr(unsafe.Pointer(&sa)),
		windows.PAGE_READWRITE,
		0,
		sensorShmSize,
		uintptr(unsafe.Pointer(namePtr)),
	)
	if h == 0 {
		return 0, 0, fmt.Errorf("CreateFileMappingW failed: %v", callErr)
	}
	viewPtr, _, mapErr := procMapViewOfFile.Call(h, windows.FILE_MAP_WRITE, 0, 0, sensorShmSize)
	if viewPtr == 0 {
		_ = windows.CloseHandle(windows.Handle(h))
		return 0, 0, fmt.Errorf("MapViewOfFile failed: %v", mapErr)
	}
	return windows.Handle(h), viewPtr, nil
}

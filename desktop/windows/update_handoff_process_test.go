package desktop

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

func TestUpdateHandoffJobHelper(t *testing.T) {
	root := os.Getenv("WEBDAVMOUNT_HANDOFF_CHILD_ROOT")
	if root == "" {
		t.Skip("isolated process helper")
	}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	info := windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION{}
	info.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE | windows.JOB_OBJECT_LIMIT_BREAKAWAY_OK
	if _, err = windows.SetInformationJobObject(job, windows.JobObjectExtendedLimitInformation, uintptr(unsafe.Pointer(&info)), uint32(unsafe.Sizeof(info))); err != nil {
		t.Fatal(err)
	}
	if err = windows.AssignProcessToJobObject(job, windows.CurrentProcess()); err != nil {
		t.Fatal(err)
	}
	stub := filepath.Join(root, "setup.exe")
	ordinary := exec.Command(stub, "--ordinary")
	ordinary.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	if err = ordinary.Start(); err != nil {
		t.Fatal(err)
	}
	ordinary.Process.Release()
	if err = startUpdateInstaller(stub); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		_, a := os.Stat(filepath.Join(root, "started"))
		_, b := os.Stat(filepath.Join(root, "ordinary"))
		if a == nil && b == nil {
			os.Exit(0)
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("children did not start")
}

func TestUpdateInstallerSurvivesExitWhileOrdinaryTransferStops(t *testing.T) {
	if os.Getenv("WEBDAVMOUNT_HANDOFF_ACCEPTANCE") != "1" {
		t.Skip("opt-in real Windows job handoff")
	}
	root := t.TempDir()
	source := `package main
import("os";"path/filepath";"strconv";"strings";"syscall";"time")
func main(){root:=os.Getenv("WEBDAVMOUNT_HANDOFF_CHILD_ROOT");if len(os.Args)==2&&os.Args[1]=="--ordinary"{os.WriteFile(filepath.Join(root,"ordinary"),[]byte(strconv.Itoa(os.Getpid())),0600);time.Sleep(time.Minute);return};if len(os.Args)!=2{os.Exit(2)};pid,e:=strconv.Atoi(strings.TrimPrefix(os.Args[1],"/WAITPID="));if e!=nil{os.Exit(3)};os.WriteFile(filepath.Join(root,"started"),[]byte(strconv.Itoa(os.Getpid())),0600);h,e:=syscall.OpenProcess(0x100000,false,uint32(pid));if e==nil{n,e:=syscall.WaitForSingleObject(h,30000);syscall.CloseHandle(h);if e!=nil||n!=0{os.Exit(4)}};os.WriteFile(filepath.Join(root,"survived"),[]byte("installer survived and parent exited"),0600)}
`
	src := filepath.Join(root, "stub.go")
	if err := os.WriteFile(src, []byte(source), 0600); err != nil {
		t.Fatal(err)
	}
	build := exec.Command("go", "build", "-ldflags=-H windowsgui", "-o", filepath.Join(root, "setup.exe"), src)
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("fixture build: %v %s", err, out)
	}
	exe, _ := os.Executable()
	cmd := exec.Command(exe, "-test.run=^TestUpdateHandoffJobHelper$", "-test.count=1")
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.Env = append(os.Environ(), "WEBDAVMOUNT_HANDOFF_CHILD_ROOT="+root)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("handoff helper: %v %s", err, out)
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := os.Stat(filepath.Join(root, "survived")); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("installer was killed with client job")
		}
		time.Sleep(10 * time.Millisecond)
	}
	data, err := os.ReadFile(filepath.Join(root, "ordinary"))
	if err != nil {
		t.Fatal(err)
	}
	pid, _ := strconv.Atoi(string(data))
	h, err := windows.OpenProcess(windows.SYNCHRONIZE, false, uint32(pid))
	if err == nil {
		defer windows.CloseHandle(h)
		result, e := windows.WaitForSingleObject(h, 5000)
		if e != nil || result != windows.WAIT_OBJECT_0 {
			t.Fatal("ordinary transfer survived client job", result, e)
		}
	}
	t.Log(fmt.Sprintf("PASS: installer waited for client and survived; ordinary engine child %d terminated", pid))
}

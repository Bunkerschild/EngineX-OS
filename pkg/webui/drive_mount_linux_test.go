package webui

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/Cd1s/EngineX-OS/pkg/enginedb"
	"github.com/Cd1s/EngineX-OS/pkg/rbstate"
	"golang.org/x/sys/unix"
)

func TestDriveMountInsertion(t *testing.T) {
	if os.Getenv("TEST_DRIVE_MOUNTS") == "" {
		cmd := exec.Command(os.Args[0], "-test.run=^TestDriveMountInsertion$", "-test.v")
		cmd.SysProcAttr = &syscall.SysProcAttr{Cloneflags: syscall.CLONE_NEWNS}
		cmd.Env = append(os.Environ(), "TEST_DRIVE_MOUNTS=1")
		out, err := cmd.CombinedOutput()
		if errors.Is(err, syscall.EPERM) {
			t.Skip("needs permission to mount in a private namespace")
		}
		if err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		t.Logf("%s", out)
		return
	}
	if err := unix.Mount("", "/", "", unix.MS_REC|unix.MS_PRIVATE, ""); err != nil {
		t.Fatal(err)
	}
	media := t.TempDir()
	s := New(Config{MediaRoot: media, DataRoot: t.TempDir(), StateDir: t.TempDir()}, nil)
	defer s.Close()
	if got := listedMount(t, s, internalDriveName); got != "internal" {
		t.Fatalf("internal storage: %q", got)
	}
	mount := func(name string) string {
		p := filepath.Join(media, name)
		if err := os.MkdirAll(p, 0755); err != nil {
			t.Fatal(err)
		}
		if err := unix.Mount("tmpfs", p, "tmpfs", 0, "size=1m"); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if err := unix.Unmount(p, 0); err != nil && !errors.Is(err, unix.EINVAL) {
				t.Error(err)
			}
		})
		return listedMount(t, s, name)
	}
	a, b := mount("CARD"), mount("USB")
	if a == b || a != listedMount(t, s, "CARD") {
		t.Fatal(a, b)
	}
	// Accept the request, then exchange the drive before the writer takes its lock.
	root := filepath.Join(media, "CARD")
	ctx, err := s.guardMount(t.Context(), root, &a)
	if err != nil {
		t.Fatal(err)
	}
	if err := unix.Unmount(root, 0); err != nil {
		t.Fatal(err)
	}
	again := mount("CARD")
	t.Logf("CARD %s USB %s CARD again %s", a, b, again)
	if a == again || b == again {
		t.Fatal("reused mount")
	}
	if _, release, err := enginedb.HoldForEdit(ctx, root); !errors.Is(err, errDriveChanged) {
		if release != nil {
			release()
		}
		t.Fatalf("old request under the new mount's lock: %v", err)
	}

	// Check the ordering itself, and that the rejection released the lock.
	ctx = rbstate.WithMountCheck(t.Context(), func() error {
		if release, err := rbstate.LockVolume(root, 0); !errors.Is(err, rbstate.ErrLocked) {
			if release != nil {
				release()
			}
			t.Fatalf("checked without the volume lock: %v", err)
		}
		return errDriveChanged
	})
	if _, _, err := enginedb.HoldForEdit(ctx, root); !errors.Is(err, errDriveChanged) {
		t.Fatalf("expected refusal under lock: %v", err)
	}
}

package main

import (
	"fmt"
	"os"
	"os/exec"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestSingleInstance(t *testing.T) {
	name := fmt.Sprintf(`Local\HueyWin.Test.%d.%d`, os.Getpid(), time.Now().UnixNano())
	first, primary, err := acquireNamedInstance(name)
	if err != nil {
		t.Fatal(err)
	}
	if !primary {
		first.Close()
		t.Fatal("first launch was not primary")
	}
	defer first.Close()

	second, primary, err := acquireNamedInstance(name)
	if err != nil {
		t.Fatal(err)
	}
	if primary {
		second.Close()
		t.Fatal("second launch became primary")
	}

	// Signal before Listen: a launch during startup must not get lost.
	if err := windows.SetEvent(second.activate); err != nil {
		second.Close()
		t.Fatal(err)
	}
	second.Close()
	activated := make(chan struct{}, 1)
	first.Listen(func() { activated <- struct{}{} })
	waitForActivation(t, activated)

	third, primary, err := acquireNamedInstance(name)
	if err != nil {
		t.Fatal(err)
	}
	defer third.Close()
	if primary {
		t.Fatal("closing secondary released primary's mutex")
	}
	if err := windows.SetEvent(third.activate); err != nil {
		t.Fatal(err)
	}
	waitForActivation(t, activated)
}

func TestSingleInstanceReleasesHandles(t *testing.T) {
	name := fmt.Sprintf(`Local\HueyWin.Test.%d.%d`, os.Getpid(), time.Now().UnixNano())
	first, _, err := acquireNamedInstance(name)
	if err != nil {
		t.Fatal(err)
	}
	first.Listen(func() {})
	first.Close()

	next, primary, err := acquireNamedInstance(name)
	if err != nil {
		t.Fatal(err)
	}
	defer next.Close()
	if !primary {
		t.Fatal("launch after shutdown was not primary")
	}
}

func TestSingleInstanceAcrossProcesses(t *testing.T) {
	const envKey = "HUEY_TEST_INSTANCE_NAME"
	if name := os.Getenv(envKey); name != "" {
		second, primary, err := acquireNamedInstance(name)
		if err != nil {
			t.Fatal(err)
		}
		defer second.Close()
		if primary {
			t.Fatal("separate process became primary")
		}
		if err := windows.SetEvent(second.activate); err != nil {
			t.Fatal(err)
		}
		return
	}

	name := fmt.Sprintf(`Local\HueyWin.Test.%d.%d`, os.Getpid(), time.Now().UnixNano())
	first, primary, err := acquireNamedInstance(name)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Close()
	if !primary {
		t.Fatal("first launch was not primary")
	}
	activated := make(chan struct{}, 1)
	first.Listen(func() { activated <- struct{}{} })
	cmd := exec.Command(os.Args[0], "-test.run=^TestSingleInstanceAcrossProcesses$", "-test.timeout=10s")
	cmd.Env = append(os.Environ(), envKey+"="+name)
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("second process failed: %v\n%s", err, output)
	}
	waitForActivation(t, activated)
}

func waitForActivation(t *testing.T, activated <-chan struct{}) {
	t.Helper()
	select {
	case <-activated:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for window activation")
	}
}

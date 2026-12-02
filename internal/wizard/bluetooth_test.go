package wizard

// The Bluetooth read (swarm-erj.57). The probe's two dependencies - the kernel
// directory and the tool - are passed in, so these tests need neither a Bluetooth
// stack nor a running daemon, and a machine with no adapter can still rehearse.

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// fakeTool writes a stand-in bluetoothctl that prints out.
func fakeTool(t *testing.T, out string, exit int) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "bluetoothctl")
	script := "#!/bin/sh\nprintf '%s'\n"
	if exit != 0 {
		script += "exit 1\n"
	}
	if err := os.WriteFile(path, []byte(strings.Replace(script, "%s", out, 1)), 0o755); err != nil {
		t.Fatalf("writing the fake tool: %v", err)
	}
	return path
}

// fakeSys makes a /sys/class/bluetooth stand-in with the given adapters.
func fakeSys(t *testing.T, adapters ...string) string {
	t.Helper()
	dir := t.TempDir()
	for _, a := range adapters {
		if err := os.MkdirAll(filepath.Join(dir, a), 0o755); err != nil {
			t.Fatalf("mkdir: %v", err)
		}
	}
	return dir
}

func TestReadBluetoothStates(t *testing.T) {
	cases := []struct {
		name     string
		adapters []string
		output   string
		exit     int
		want     AdapterState
	}{
		{name: "present and powered", adapters: []string{"hci0"}, output: "Controller AA:BB\n\tPowered: yes\n", want: AdapterReady},
		{name: "present and off", adapters: []string{"hci0"}, output: "Controller AA:BB\n\tPowered: no\n", want: AdapterPoweredOff},
		{name: "no adapter", adapters: nil, output: "", want: AdapterAbsent},
		{name: "tool fails", adapters: []string{"hci0"}, output: "", exit: 1, want: AdapterUnknown},
		{name: "tool says nothing about power", adapters: []string{"hci0"}, output: "Controller AA:BB\n", want: AdapterUnknown},
	}
	for _, tc := range cases {
		tool := fakeTool(t, tc.output, tc.exit)
		got := readBluetoothAt(fakeSys(t, tc.adapters...), tool, 2*time.Second)
		if got.State != tc.want {
			t.Errorf("%s: state = %v (%q), want %v", tc.name, got.State, got.Detail, tc.want)
		}
	}
}

// A hung tool is not an adapter state: the probe gives up and says why.
func TestReadBluetoothGivesUpOnAHungTool(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "sleepy")
	if err := os.WriteFile(path, []byte("#!/bin/sh\nsleep 5\n"), 0o755); err != nil {
		t.Fatalf("writing: %v", err)
	}
	start := time.Now()
	got := readBluetoothAt(fakeSys(t, "hci0"), path, 150*time.Millisecond)
	if got.State != AdapterUnknown {
		t.Fatalf("a hung tool reported %v, want unknown", got.State)
	}
	if time.Since(start) > 2*time.Second {
		t.Fatalf("the probe took %s; it must give up at its timeout", time.Since(start))
	}
	if !strings.Contains(got.Detail, "did not answer") {
		t.Fatalf("the detail does not say what happened: %q", got.Detail)
	}
}

// A missing kernel directory is "no adapter", not an error: a machine without
// Bluetooth is a state this wizard has a sentence for.
func TestMissingSysDirIsNoAdapter(t *testing.T) {
	got := readBluetoothAt(filepath.Join(t.TempDir(), "absent"), fakeTool(t, "", 0), time.Second)
	if got.State != AdapterAbsent {
		t.Fatalf("state = %v, want absent", got.State)
	}
}

func TestParsePowerState(t *testing.T) {
	cases := map[string]struct {
		powered bool
		found   bool
	}{
		"\tPowered: yes\n": {true, true},
		"\tPowered: no\n":  {false, true},
		"Powered: yes\n":   {true, true},
		"PowerState: on\n": {false, false},
		"":                 {false, false},
	}
	for out, want := range cases {
		powered, found := ParsePowerState(out)
		if powered != want.powered || found != want.found {
			t.Errorf("ParsePowerState(%q) = %t, %t; want %t, %t", out, powered, found, want.powered, want.found)
		}
	}
}

// The unavailable probe claims nothing, and its text says so.
func TestUnavailableProbeClaimsNothing(t *testing.T) {
	got := BluetoothUnavailable()
	if got.State == AdapterReady || got.State == AdapterPoweredOff {
		t.Fatalf("the unavailable probe reported %v", got.State)
	}
	if !strings.Contains(got.Text(), "could not be read") {
		t.Fatalf("the row text claims more than the probe knows: %q", got.Text())
	}
}

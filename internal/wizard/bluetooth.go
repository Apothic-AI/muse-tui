package wizard

// The Bluetooth read (docs/design/wizard.md S1; swarm-erj.57).
//
// Adapter presence is a filesystem fact and power state is BlueZ's answer, so the
// two are read separately and reported as what they are. The probe is a function
// value rather than a method on a struct so a screen can be rendered from a fixture
// without a Bluetooth stack, and so a machine with none can still rehearse.
//
// Why bluetoothctl rather than a D-Bus client: this module has no D-Bus dependency,
// and adding one to ask a single property would be a large dependency for a small
// question. bluetoothctl is BlueZ's own client - the answer it prints is BlueZ's
// answer, not a second opinion - and the seam here is narrow enough that a later
// bead can swap the implementation for godbus without touching a screen. That
// deviation from "over the system bus" is named here rather than hidden.

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// AdapterState is what the probe could establish.
type AdapterState int

const (
	// AdapterReady: an adapter is present and powered.
	AdapterReady AdapterState = iota
	// AdapterAbsent: there is no Bluetooth adapter at all.
	AdapterAbsent
	// AdapterPoweredOff: an adapter exists and is switched off.
	AdapterPoweredOff
	// AdapterUnknown: BlueZ could not be asked, so nothing is claimed either way.
	AdapterUnknown
)

// Bluetooth is the probe's answer.
type AdapterReport struct {
	State AdapterState
	// Name is the adapter's kernel name ("hci0") when one exists.
	Name string
	// Detail is the reason, for AdapterUnknown: what failed, in words a person
	// can act on.
	Detail string
}

// AdapterProbe answers the Bluetooth question. A nil probe is treated as
// AdapterUnknown, never as ready.
type AdapterProbe func() AdapterReport

// BluetoothUnavailable is the probe for a build or a test that has no real read:
// it claims nothing.
func BluetoothUnavailable() AdapterReport {
	return AdapterReport{State: AdapterUnknown, Detail: "no Bluetooth probe is configured"}
}

// AdapterNames lists the kernel adapters, cheapest first: a machine with no
// /sys/class/bluetooth entry has no adapter, and that is a fact no daemon owns.
func AdapterNames(sysClass string) ([]string, error) {
	entries, err := os.ReadDir(sysClass)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	names := make([]string, 0, len(entries))
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "hci") {
			names = append(names, e.Name())
		}
	}
	return names, nil
}

// ParsePowerState reads bluetoothctl's `show` output. It reports found=false when
// the line is absent, which is the difference between "off" and "not answered".
func ParsePowerState(out string) (powered, found bool) {
	for _, line := range strings.Split(out, "\n") {
		key, value, ok := strings.Cut(strings.TrimSpace(line), ":")
		if !ok || !strings.EqualFold(strings.TrimSpace(key), "Powered") {
			continue
		}
		return strings.EqualFold(strings.TrimSpace(value), "yes"), true
	}
	return false, false
}

// ReadBluetooth is the real probe: /sys for presence, bluetoothctl for power.
func ReadBluetooth() AdapterReport {
	return readBluetoothAt(bluetoothSysClassPath, "bluetoothctl", 3*time.Second)
}

// readBluetoothAt is ReadBluetooth with its two dependencies passed in, so the
// behaviour is testable without a Bluetooth stack or a daemon.
func readBluetoothAt(sysClass, tool string, timeout time.Duration) AdapterReport {
	names, err := AdapterNames(sysClass)
	if err != nil {
		return AdapterReport{State: AdapterUnknown, Detail: "the kernel's Bluetooth directory could not be read: " + err.Error()}
	}
	if len(names) == 0 {
		return AdapterReport{State: AdapterAbsent}
	}
	name := names[0]

	cmd := exec.Command(tool, "show")
	done := make(chan struct{})
	var out []byte
	var runErr error
	go func() {
		out, runErr = cmd.Output()
		close(done)
	}()
	select {
	case <-done:
	case <-time.After(timeout):
		_ = cmd.Process.Kill()
		return AdapterReport{State: AdapterUnknown, Name: name, Detail: tool + " did not answer within " + timeout.String()}
	}
	if runErr != nil {
		return AdapterReport{State: AdapterUnknown, Name: name, Detail: tool + " could not be run: " + runErr.Error()}
	}
	powered, found := ParsePowerState(string(out))
	if !found {
		return AdapterReport{State: AdapterUnknown, Name: name, Detail: tool + " reported no power state for " + name}
	}
	if !powered {
		return AdapterReport{State: AdapterPoweredOff, Name: name}
	}
	return AdapterReport{State: AdapterReady, Name: name}
}

// Text is the adapter row's value: "hci0 - powered" or what was actually found.
func (b AdapterReport) Text() string {
	switch b.State {
	case AdapterReady:
		return b.Name + " - powered"
	case AdapterPoweredOff:
		return b.Name + " - switched off"
	case AdapterAbsent:
		return "none"
	}
	if b.Name != "" {
		return b.Name + " - could not be read"
	}
	return "could not be read"
}

// bluetoothSysClassPath is where the kernel keeps the adapters: named so the
// probe and a test agree without a second literal.
const bluetoothSysClassPath = "/sys/class/bluetooth"

// -- the adapter's address, for the device name -----------------------------

// ReadAdapterAddress returns the first Bluetooth adapter's address, or "" when
// none can be read. The pairing screen needs it for exactly one thing: the
// mechanics' naming rule (provision.DeviceName) turns the address into the name a
// person looks for on their phone.
//
// It reads sysfs rather than spawning bluetoothctl, because the address is one
// file and a spawn per frame is not a probe. An unreadable path is an empty
// string, and the screen then shows the mechanics' own fallback name instead of
// guessing at one.
func ReadAdapterAddress() string {
	return readAdapterAddressAt(bluetoothSysClassPath, "/sys/class/bluetooth")
}

// readAdapterAddressAt takes the sysfs roots so a test can describe a machine.
func readAdapterAddressAt(paths ...string) string {
	for _, root := range paths {
		entries, err := os.ReadDir(root)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if !strings.HasPrefix(entry.Name(), "hci") {
				continue
			}
			raw, err := os.ReadFile(filepath.Join(root, entry.Name(), "address"))
			if err != nil {
				continue
			}
			address := strings.TrimSpace(string(raw))
			if address != "" {
				return address
			}
		}
	}
	return ""
}

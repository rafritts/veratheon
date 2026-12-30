package hostcfg

import (
	"net"
	"net/http"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	deviceFile     = "device-settings.json"
	maxDeviceKeys  = 64
	maxMachines    = 200
	maxSettingText = 200
)

var settingKeyRe = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_]{0,39}$`)

// SettingValue holds one timestamped device setting entry.
type SettingValue struct {
	V  any   `json:"v"`
	At int64 `json:"at"`
}

type machineRec struct {
	Settings map[string]SettingValue `json:"settings"`
	Touched  int64                   `json:"touched"`
}

type deviceFileData struct {
	Machines map[string]machineRec `json:"machines"`
}

// DeviceSettings stores per-machine settings synced across hosts on a tailnet.
type DeviceSettings struct {
	mu       sync.Mutex
	dir      string
	machines map[string]machineRec
}

// LoadDeviceSettings reads device-settings.json from dir.
func LoadDeviceSettings(dir string) *DeviceSettings {
	ds := &DeviceSettings{dir: dir, machines: map[string]machineRec{}}
	var f deviceFileData
	if err := ReadJSON(dir, deviceFile, &f); err == nil {
		for m, rec := range f.Machines {
			if net.ParseIP(m) != nil {
				ds.machines[m] = machineRec{Settings: cleanSettings(rec.Settings), Touched: rec.Touched}
			}
		}
	}
	return ds
}

// MachineOf extracts the tailnet client IP from X-Forwarded-For when arriving via loopback.
func MachineOf(r *http.Request) string {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		host = r.RemoteAddr
	}
	ip := net.ParseIP(host)
	if ip == nil || !ip.IsLoopback() {
		return ""
	}
	xff := strings.Join(r.Header.Values("X-Forwarded-For"), ",")
	if xff == "" {
		return ""
	}
	parts := strings.Split(xff, ",")
	for i := len(parts) - 1; i >= 0; i-- {
		s := strings.TrimSpace(parts[i])
		if s == "" {
			continue
		}
		if h, _, err := net.SplitHostPort(s); err == nil {
			s = h
		}
		s = strings.Trim(s, "[]")
		if parsed := net.ParseIP(s); parsed != nil {
			return strings.ToLower(parsed.String())
		}
	}
	return ""
}

func goodSettingVal(v any) bool {
	switch x := v.(type) {
	case nil, bool, float64:
		return true
	case string:
		return len(x) <= maxSettingText
	default:
		return false
	}
}

func cleanSettings(in map[string]SettingValue) map[string]SettingValue {
	out := map[string]SettingValue{}
	now := time.Now().UnixMilli()
	for k, e := range in {
		if len(out) >= maxDeviceKeys {
			break
		}
		if !settingKeyRe.MatchString(k) || !goodSettingVal(e.V) {
			continue
		}
		if e.At < 0 || e.At > now+24*3600*1000 {
			continue
		}
		out[k] = e
	}
	return out
}

// Get returns stored settings for machine.
func (d *DeviceSettings) Get(machine string) map[string]SettingValue {
	d.mu.Lock()
	defer d.mu.Unlock()
	rec, ok := d.machines[machine]
	if !ok {
		return map[string]SettingValue{}
	}
	cp := make(map[string]SettingValue, len(rec.Settings))
	for k, v := range rec.Settings {
		cp[k] = v
	}
	return cp
}

// Put merges incoming settings (newer timestamp wins) and persists changes.
func (d *DeviceSettings) Put(machine string, incoming map[string]SettingValue) map[string]SettingValue {
	clean := cleanSettings(incoming)
	d.mu.Lock()
	prev := d.machines[machine].Settings
	merged := make(map[string]SettingValue, len(prev))
	for k, v := range prev {
		merged[k] = v
	}
	changed := false
	for k, e := range clean {
		cur, exists := merged[k]
		if !exists && len(merged) >= maxDeviceKeys {
			continue
		}
		if !exists || e.At > cur.At {
			merged[k] = e
			changed = true
		}
	}
	if changed {
		d.machines[machine] = machineRec{Settings: merged, Touched: time.Now().UnixMilli()}
		d.pruneLocked()
		snap := deviceFileData{Machines: make(map[string]machineRec, len(d.machines))}
		for k, v := range d.machines {
			snap.Machines[k] = v
		}
		_ = WriteJSON(d.dir, deviceFile, snap)
		d.mu.Unlock()
		return merged
	}
	d.mu.Unlock()
	return merged
}

func (d *DeviceSettings) pruneLocked() {
	if len(d.machines) <= maxMachines {
		return
	}
	type pair struct {
		m string
		t int64
	}
	list := make([]pair, 0, len(d.machines))
	for m, rec := range d.machines {
		list = append(list, pair{m, rec.Touched})
	}
	sort.Slice(list, func(i, j int) bool { return list[i].t > list[j].t })
	for _, p := range list[maxMachines:] {
		delete(d.machines, p.m)
	}
}

//go:build windows

package main

// Mesures du HUD performance (repris de lib/sysinfo.js) : compteurs PDH de Windows et ping ICMP.
// Aucun programme lancé en plus ; ne tourne que quand le HUD performance est affiché.

import (
	"encoding/binary"
	"fmt"
	"math"
	"net"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	pdh                          = windows.NewLazySystemDLL("pdh.dll")
	pPdhOpenQueryW               = pdh.NewProc("PdhOpenQueryW")
	pPdhAddEnglishCounterW       = pdh.NewProc("PdhAddEnglishCounterW")
	pPdhCollectQueryData         = pdh.NewProc("PdhCollectQueryData")
	pPdhGetFormattedCounterArray = pdh.NewProc("PdhGetFormattedCounterArrayW")
	pPdhCloseQuery               = pdh.NewProc("PdhCloseQuery")

	iphlpapi         = windows.NewLazySystemDLL("iphlpapi.dll")
	pIcmpCreateFile  = iphlpapi.NewProc("IcmpCreateFile")
	pIcmpCloseHandle = iphlpapi.NewProc("IcmpCloseHandle")
	pIcmpSendEcho    = iphlpapi.NewProc("IcmpSendEcho")
)

var pdhCounters = []struct{ key, path string }{
	{"cpu", `\Processor Information(_Total)\% Processor Utility`},
	{"gpu", `\GPU Engine(*engtype_3D)\Utilization Percentage`},
	{"download", `\Network Interface(*)\Bytes Received/sec`},
}

const (
	pdhFmtDouble   = 0x200
	pdhFmtNoCap100 = 0x8000
	pdhMoreData    = 0x800007d2
	pdhItemSize    = 24
	statsHistory   = 60
	pingEvery      = 2
)

type statsHistoryT struct {
	CPU  []float64 `json:"cpu"`
	GPU  []float64 `json:"gpu"`
	Ping []float64 `json:"ping"`
}

type Stats struct {
	CPU      *float64      `json:"cpu"`
	GPU      *float64      `json:"gpu"`
	RAMUsed  *float64      `json:"ramUsed"`
	RAMTotal float64       `json:"ramTotal"`
	Ping     *float64      `json:"ping"`
	Download *float64      `json:"download"`
	History  statsHistoryT `json:"history"`
}

type SystemMonitor struct {
	query    uintptr
	counters map[string]uintptr
	timer    uintptr
	icmp     uintptr
	pingHost string
	pingIP   net.IP
	tick     int
	pinging  bool
	last     Stats
	onSample func(Stats)
}

func newSystemMonitor(onSample func(Stats)) *SystemMonitor {
	total, _ := memoryStatus()
	return &SystemMonitor{pingHost: "1.1.1.1", onSample: onSample, counters: map[string]uintptr{},
		last: Stats{RAMTotal: float64(total), History: statsHistoryT{CPU: []float64{}, GPU: []float64{}, Ping: []float64{}}}}
}

func (m *SystemMonitor) running() bool { return m.timer != 0 }

func (m *SystemMonitor) setPingHost(host string) {
	if host != m.pingHost {
		m.pingHost = host
		m.pingIP = nil
	}
}

func (m *SystemMonitor) start() error {
	if m.timer != 0 {
		return nil
	}
	var q uintptr
	if r, _, _ := pPdhOpenQueryW.Call(0, 0, uintptr(unsafe.Pointer(&q))); r != 0 {
		return fmt.Errorf("Ouverture des compteurs : compteur Windows indisponible (code 0x%x).", r)
	}
	m.query = q
	for _, c := range pdhCounters {
		var h uintptr
		if r, _, _ := pPdhAddEnglishCounterW.Call(q, uintptr(unsafe.Pointer(u16(c.path))), 0, uintptr(unsafe.Pointer(&h))); r != 0 {
			pPdhCloseQuery.Call(q)
			m.query = 0
			return fmt.Errorf("%s : compteur Windows indisponible (code 0x%x).", c.key, r)
		}
		m.counters[c.key] = h
	}
	pPdhCollectQueryData.Call(q)
	m.icmp, _, _ = pIcmpCreateFile.Call()
	m.timer = ui.every(1000, m.sample)
	return nil
}

func (m *SystemMonitor) stop() {
	if m.timer == 0 {
		return
	}
	ui.cancel(m.timer)
	m.timer = 0
	pPdhCloseQuery.Call(m.query)
	m.query = 0
	m.counters = map[string]uintptr{}
	icmp := m.icmp
	m.icmp = 0
	if !m.pinging {
		pIcmpCloseHandle.Call(icmp)
	} else {
		go func() { // le ping en cours finit d'abord (1 s au plus)
			for i := 0; i < 20; i++ {
				windows.SleepEx(100, false)
			}
			pIcmpCloseHandle.Call(icmp)
		}()
	}
}

func sumCounter(counter uintptr) *float64 {
	var size, count uint32
	format := uintptr(pdhFmtDouble | pdhFmtNoCap100)
	r, _, _ := pPdhGetFormattedCounterArray.Call(counter, format, uintptr(unsafe.Pointer(&size)), uintptr(unsafe.Pointer(&count)), 0)
	if uint32(r) != pdhMoreData || size == 0 {
		return nil // pas encore deux mesures, ou aucune instance (pas de réseau…)
	}
	items := make([]byte, size)
	r, _, _ = pPdhGetFormattedCounterArray.Call(counter, format, uintptr(unsafe.Pointer(&size)), uintptr(unsafe.Pointer(&count)), uintptr(unsafe.Pointer(&items[0])))
	if r != 0 {
		return nil
	}
	sum := 0.0
	for i := 0; i < int(count) && (i+1)*pdhItemSize <= len(items); i++ {
		status := binary.LittleEndian.Uint32(items[i*pdhItemSize+8:])
		if status == 0 || status == 1 {
			sum += math.Float64frombits(binary.LittleEndian.Uint64(items[i*pdhItemSize+16:]))
		}
	}
	return &sum
}

func capPct(v *float64) *float64 {
	if v == nil {
		return nil
	}
	x := math.Min(100, *v)
	return &x
}

func pushHistory(list []float64, v float64) []float64 {
	list = append(list, v)
	if len(list) > statsHistory {
		list = list[len(list)-statsHistory:]
	}
	return list
}

func (m *SystemMonitor) sample() {
	if m.query == 0 {
		return
	}
	pPdhCollectQueryData.Call(m.query)
	m.last.CPU = capPct(sumCounter(m.counters["cpu"]))
	m.last.GPU = capPct(sumCounter(m.counters["gpu"]))
	m.last.Download = sumCounter(m.counters["download"])
	total, avail := memoryStatus()
	used := float64(total - avail)
	m.last.RAMTotal = float64(total)
	m.last.RAMUsed = &used
	if m.last.CPU != nil {
		m.last.History.CPU = pushHistory(m.last.History.CPU, *m.last.CPU)
	}
	if m.last.GPU != nil {
		m.last.History.GPU = pushHistory(m.last.History.GPU, *m.last.GPU)
	}
	if m.tick%pingEvery == 0 {
		m.ping()
	}
	m.tick++
	m.onSample(m.snapshot())
}

// Le ping attend sur une goroutine, jamais sur le fil de l'interface.
func (m *SystemMonitor) ping() {
	if m.pinging || m.icmp == 0 {
		return
	}
	m.pinging = true
	icmp, host, ip := m.icmp, m.pingHost, m.pingIP
	go func() {
		var rtt *float64
		var resolved net.IP
		func() {
			defer func() { recover() }()
			resolved = ip
			if resolved == nil {
				if parsed := net.ParseIP(host).To4(); parsed != nil {
					resolved = parsed
				} else if addrs, err := net.LookupIP(host); err == nil {
					for _, a := range addrs {
						if v4 := a.To4(); v4 != nil {
							resolved = v4
							break
						}
					}
				}
			}
			if resolved == nil {
				return
			}
			dest := binary.LittleEndian.Uint32(resolved.To4())
			data := make([]byte, 32)
			for i := range data {
				data[i] = 0x70
			}
			reply := make([]byte, 128)
			n, _, _ := pIcmpSendEcho.Call(icmp, uintptr(dest), uintptr(unsafe.Pointer(&data[0])), 32, 0, uintptr(unsafe.Pointer(&reply[0])), 128, 1000)
			if n > 0 && binary.LittleEndian.Uint32(reply[4:]) == 0 {
				v := float64(binary.LittleEndian.Uint32(reply[8:]))
				rtt = &v
			}
		}()
		ui.post(func() {
			m.pinging = false
			if m.icmp != icmp {
				return
			}
			if resolved != nil && host == m.pingHost {
				m.pingIP = resolved
			}
			m.last.Ping = rtt // hors ligne ou hôte introuvable : le HUD affiche « — »
			if rtt != nil {
				m.last.History.Ping = pushHistory(m.last.History.Ping, *rtt)
			}
		})
	}()
}

func (m *SystemMonitor) snapshot() Stats {
	s := m.last
	s.History = statsHistoryT{
		CPU:  append([]float64{}, m.last.History.CPU...),
		GPU:  append([]float64{}, m.last.History.GPU...),
		Ping: append([]float64{}, m.last.History.Ping...),
	}
	return s
}

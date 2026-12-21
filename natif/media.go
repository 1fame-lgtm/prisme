//go:build windows

package main

// Musique en cours (repris de lib/media.js) : contrôles multimédias de Windows lus par un PowerShell caché,
// lancé seulement quand le HUD musique est affiché. Paroles synchronisées : LRCLIB (titre, artiste, durée).

import (
	"bufio"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"net/url"
	"os/exec"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode/utf16"
)

const (
	lrclibSearch      = "https://lrclib.net/api/search"
	lrclibAgent       = "Prisme/1.0 (appli Windows libre)"
	durationTolerance = 4
	mediaRestartMs    = 5000
)

const mediaScript = "$ErrorActionPreference = 'Stop'\n" +
	"Add-Type -AssemblyName System.Runtime.WindowsRuntime\n" +
	"$asTask = ([System.WindowsRuntimeSystemExtensions].GetMethods() | Where-Object { $_.Name -eq 'AsTask' -and $_.GetParameters().Count -eq 1 -and $_.GetParameters()[0].ParameterType.Name -eq 'IAsyncOperation`1' })[0]\n" +
	"function Await($op, [Type]$type) { $t = $asTask.MakeGenericMethod($type).Invoke($null, @($op)); $t.Wait(-1) | Out-Null; $t.Result }\n" +
	"$null = [Windows.Media.Control.GlobalSystemMediaTransportControlsSessionManager, Windows.Media.Control, ContentType = WindowsRuntime]\n" +
	"$null = [Windows.Storage.Streams.DataReader, Windows.Storage.Streams, ContentType = WindowsRuntime]\n" +
	"$mgr = Await ([Windows.Media.Control.GlobalSystemMediaTransportControlsSessionManager]::RequestAsync()) ([Windows.Media.Control.GlobalSystemMediaTransportControlsSessionManager])\n" +
	"$lastKey = ''\n" +
	"while ($true) {\n" +
	"  $out = @{ none = $true }\n" +
	"  try {\n" +
	"    $s = $mgr.GetCurrentSession()\n" +
	"    if ($s) {\n" +
	"      $p = Await ($s.TryGetMediaPropertiesAsync()) ([Windows.Media.Control.GlobalSystemMediaTransportControlsSessionMediaProperties])\n" +
	"      $tl = $s.GetTimelineProperties()\n" +
	"      $pb = $s.GetPlaybackInfo()\n" +
	"      $key = \"$($p.Artist)|$($p.Title)\"\n" +
	"      $out = @{\n" +
	"        app = $s.SourceAppUserModelId; title = $p.Title; artist = $p.Artist; album = $p.AlbumTitle\n" +
	"        status = [string]$pb.PlaybackStatus\n" +
	"        position = $tl.Position.TotalSeconds; duration = $tl.EndTime.TotalSeconds\n" +
	"        updated = $tl.LastUpdatedTime.ToUnixTimeMilliseconds(); key = $key\n" +
	"      }\n" +
	"      if ($key -ne $lastKey -and $p.Thumbnail) {\n" +
	"        $stream = Await ($p.Thumbnail.OpenReadAsync()) ([Windows.Storage.Streams.IRandomAccessStreamWithContentType])\n" +
	"        $size = [uint32]$stream.Size\n" +
	"        if ($size -gt 0 -and $size -lt 2MB) {\n" +
	"          $reader = New-Object Windows.Storage.Streams.DataReader($stream.GetInputStreamAt(0))\n" +
	"          $null = Await ($reader.LoadAsync($size)) ([uint32])\n" +
	"          $bytes = New-Object byte[] $size\n" +
	"          $reader.ReadBytes($bytes)\n" +
	"          $out.cover = [Convert]::ToBase64String($bytes)\n" +
	"          $out.coverType = $stream.ContentType\n" +
	"        }\n" +
	"        $stream.Dispose()\n" +
	"      }\n" +
	"      $lastKey = $key\n" +
	"    }\n" +
	"  } catch { $out = @{ error = $_.Exception.Message } }\n" +
	"  [Console]::Out.WriteLine(($out | ConvertTo-Json -Compress))\n" +
	"  [Console]::Out.Flush()\n" +
	"  Start-Sleep -Milliseconds 1000\n" +
	"}\n"

func encodedMediaScript() string {
	u := utf16.Encode([]rune(mediaScript))
	b := make([]byte, len(u)*2)
	for i, c := range u {
		b[i*2] = byte(c)
		b[i*2+1] = byte(c >> 8)
	}
	return base64.StdEncoding.EncodeToString(b)
}

type lrcLine struct {
	T    float64 `json:"t"`
	Text string  `json:"text"`
}

var lrcTag = regexp.MustCompile(`\[(\d+):(\d+(?:\.\d+)?)\]`)
var lrcAnyTag = regexp.MustCompile(`\[[^\]]*\]`)

// Paroles LRC -> lignes datées (secondes), dans l'ordre.
func parseLrc(lrc string) []lrcLine {
	lines := []lrcLine{}
	for _, raw := range regexp.MustCompile(`\r?\n`).Split(lrc, -1) {
		tags := lrcTag.FindAllStringSubmatch(raw, -1)
		if len(tags) == 0 {
			continue
		}
		text := strings.TrimSpace(lrcAnyTag.ReplaceAllString(raw, ""))
		for _, t := range tags {
			m, _ := strconv.ParseFloat(t[1], 64)
			s, _ := strconv.ParseFloat(t[2], 64)
			lines = append(lines, lrcLine{m*60 + s, text})
		}
	}
	sort.SliceStable(lines, func(i, j int) bool { return lines[i].T < lines[j].T })
	return lines
}

type mediaTrack struct {
	Key      string  `json:"key"`
	App      string  `json:"app"`
	Title    string  `json:"title"`
	Artist   string  `json:"artist"`
	Album    string  `json:"album"`
	Playing  bool    `json:"playing"`
	Position float64 `json:"position"`
	Duration float64 `json:"duration"`
	Updated  float64 `json:"updated"`
	At       int64   `json:"at"`
}

type lyricsState struct {
	Loading bool      `json:"loading,omitempty"`
	None    bool      `json:"none,omitempty"`
	Error   string    `json:"error,omitempty"`
	Lines   []lrcLine `json:"lines,omitempty"`
}

type mediaCurrent struct {
	Track  *mediaTrack  `json:"track"`
	Cover  *string      `json:"cover,omitempty"`
	Lyrics *lyricsState `json:"lyrics,omitempty"`
}

type MediaWatcher struct {
	cmd          *exec.Cmd
	wanted       bool
	restartTimer uintptr
	track        *mediaTrack
	cover        *string
	lyrics       map[string]*lyricsState
	onUpdate     func(mediaCurrent)
	generation   int
}

func newMediaWatcher(onUpdate func(mediaCurrent)) *MediaWatcher {
	return &MediaWatcher{onUpdate: onUpdate, lyrics: map[string]*lyricsState{}}
}

func (m *MediaWatcher) pid() int {
	if m.cmd != nil && m.cmd.Process != nil {
		return m.cmd.Process.Pid
	}
	return 0
}

func (m *MediaWatcher) start() {
	m.wanted = true
	if m.cmd != nil {
		return
	}
	ui.cancel(m.restartTimer)
	m.restartTimer = 0
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-EncodedCommand", encodedMediaScript())
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true, CreationFlags: 0x08000000} // CREATE_NO_WINDOW
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		logError("musique : %v", err)
		return
	}
	var stderr strings.Builder
	cmd.Stderr = &limitedWriter{w: &stderr, max: 2000}
	if err := cmd.Start(); err != nil {
		logError("musique : PowerShell introuvable (%v)", err)
		return
	}
	m.cmd = cmd
	m.generation++
	gen := m.generation
	go func() {
		sc := bufio.NewScanner(stdout)
		sc.Buffer(make([]byte, 64*1024), 4*1024*1024) // pochette en base64 sur une ligne
		for sc.Scan() {
			line := sc.Text()
			ui.post(func() {
				if m.generation == gen {
					m.onLine(line)
				}
			})
		}
		code := 0
		if err := cmd.Wait(); err != nil {
			code = -1
		}
		ui.post(func() {
			if m.generation != gen {
				return
			}
			m.cmd = nil
			if !m.wanted {
				return
			}
			// PowerShell s'est arrêté tout seul (rare) : relancé, l'erreur part dans les logs.
			logError("lecteur multimédia arrêté (%d) %s", code, stderr.String())
			m.restartTimer = ui.after(mediaRestartMs, m.start)
		})
	}()
}

func (m *MediaWatcher) stop() {
	m.wanted = false
	ui.cancel(m.restartTimer)
	m.restartTimer = 0
	if m.cmd != nil && m.cmd.Process != nil {
		_ = m.cmd.Process.Kill() // notre propre processus, par son identifiant
	}
	m.cmd = nil
	m.generation++
}

func (m *MediaWatcher) onLine(line string) {
	var data struct {
		Error     string  `json:"error"`
		None      bool    `json:"none"`
		Title     string  `json:"title"`
		Artist    string  `json:"artist"`
		Album     string  `json:"album"`
		App       string  `json:"app"`
		Status    string  `json:"status"`
		Position  float64 `json:"position"`
		Duration  float64 `json:"duration"`
		Updated   float64 `json:"updated"`
		Key       string  `json:"key"`
		Cover     string  `json:"cover"`
		CoverType string  `json:"coverType"`
	}
	if json.Unmarshal([]byte(line), &data) != nil {
		return
	}
	if data.Error != "" || data.None || data.Title == "" {
		m.track = nil
		m.onUpdate(m.current())
		return
	}
	changed := m.track == nil || m.track.Key != data.Key
	if data.Cover != "" {
		t := data.CoverType
		if t == "" {
			t = "image/jpeg"
		}
		c := "data:" + t + ";base64," + data.Cover
		m.cover = &c
	} else if changed {
		m.cover = nil
	}
	m.track = &mediaTrack{Key: data.Key, App: data.App, Title: data.Title, Artist: data.Artist, Album: data.Album,
		Playing: data.Status == "Playing", Position: data.Position, Duration: data.Duration, Updated: data.Updated, At: time.Now().UnixMilli()}
	if changed {
		m.loadLyrics(*m.track)
	}
	m.onUpdate(m.current())
}

func (m *MediaWatcher) loadLyrics(track mediaTrack) {
	if _, ok := m.lyrics[track.Key]; ok {
		return
	}
	m.lyrics[track.Key] = &lyricsState{Loading: true}
	if len(m.lyrics) > 200 {
		for k := range m.lyrics {
			if k != track.Key {
				delete(m.lyrics, k)
				break
			}
		}
	}
	background(func() (*lyricsState, error) { return fetchLyrics(track) }, func(st *lyricsState, err error) {
		if err != nil {
			st = &lyricsState{None: true, Error: err.Error()}
		}
		m.lyrics[track.Key] = st
		if m.track != nil && m.track.Key == track.Key {
			m.onUpdate(m.current())
		}
	})
}

var httpClient = &http.Client{Timeout: 15 * time.Second}

func fetchLyrics(track mediaTrack) (*lyricsState, error) {
	q := url.Values{"track_name": {track.Title}, "artist_name": {track.Artist}}
	req, _ := http.NewRequest("GET", lrclibSearch+"?"+q.Encode(), nil)
	req.Header.Set("User-Agent", lrclibAgent)
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 {
		return nil, fmt.Errorf("LRCLIB %d", resp.StatusCode)
	}
	var results []struct {
		Duration     float64 `json:"duration"`
		SyncedLyrics string  `json:"syncedLyrics"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&results); err != nil {
		return nil, err
	}
	synced := results[:0]
	for _, r := range results {
		if r.SyncedLyrics != "" {
			synced = append(synced, r)
		}
	}
	sort.SliceStable(synced, func(i, j int) bool {
		return math.Abs(synced[i].Duration-track.Duration) < math.Abs(synced[j].Duration-track.Duration)
	})
	for _, r := range synced {
		if track.Duration == 0 || math.Abs(r.Duration-track.Duration) <= durationTolerance {
			return &lyricsState{Lines: parseLrc(r.SyncedLyrics)}, nil
		}
	}
	return &lyricsState{None: true}, nil
}

func (m *MediaWatcher) current() mediaCurrent {
	if m.track == nil {
		return mediaCurrent{}
	}
	t := *m.track
	ly := m.lyrics[t.Key]
	if ly == nil {
		ly = &lyricsState{Loading: true}
	}
	return mediaCurrent{Track: &t, Cover: m.cover, Lyrics: ly}
}

type limitedWriter struct {
	w   *strings.Builder
	max int
}

func (l *limitedWriter) Write(p []byte) (int, error) {
	if room := l.max - l.w.Len(); room > 0 {
		if len(p) > room {
			l.w.Write(p[:room])
		} else {
			l.w.Write(p)
		}
	}
	return len(p), nil
}

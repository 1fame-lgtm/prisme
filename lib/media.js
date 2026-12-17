'use strict';

// Musique en cours (Spotify, Apple Music, Deezer, YouTube Music dans le navigateur…) via les contrôles
// multimédias de Windows, lus par un PowerShell caché qui tourne seulement quand le HUD musique est affiché.
// Paroles synchronisées : base libre LRCLIB (lrclib.net), seulement le titre, l'artiste et la durée envoyés.

const { spawn } = require('node:child_process');
const readline = require('node:readline');

const LRCLIB_SEARCH = 'https://lrclib.net/api/search';
const USER_AGENT = 'Prisme/1.0 (appli Windows libre)';
const DURATION_TOLERANCE_S = 4;
const RESTART_DELAY_MS = 5000;

const SCRIPT = String.raw`
$ErrorActionPreference = 'Stop'
Add-Type -AssemblyName System.Runtime.WindowsRuntime
$asTask = ([System.WindowsRuntimeSystemExtensions].GetMethods() | Where-Object { $_.Name -eq 'AsTask' -and $_.GetParameters().Count -eq 1 -and $_.GetParameters()[0].ParameterType.Name -eq 'IAsyncOperation${'`'}1' })[0]
function Await($op, [Type]$type) { $t = $asTask.MakeGenericMethod($type).Invoke($null, @($op)); $t.Wait(-1) | Out-Null; $t.Result }
$null = [Windows.Media.Control.GlobalSystemMediaTransportControlsSessionManager, Windows.Media.Control, ContentType = WindowsRuntime]
$null = [Windows.Storage.Streams.DataReader, Windows.Storage.Streams, ContentType = WindowsRuntime]
$mgr = Await ([Windows.Media.Control.GlobalSystemMediaTransportControlsSessionManager]::RequestAsync()) ([Windows.Media.Control.GlobalSystemMediaTransportControlsSessionManager])
$lastKey = ''
while ($true) {
  $out = @{ none = $true }
  try {
    $s = $mgr.GetCurrentSession()
    if ($s) {
      $p = Await ($s.TryGetMediaPropertiesAsync()) ([Windows.Media.Control.GlobalSystemMediaTransportControlsSessionMediaProperties])
      $tl = $s.GetTimelineProperties()
      $pb = $s.GetPlaybackInfo()
      $key = "$($p.Artist)|$($p.Title)"
      $out = @{
        app = $s.SourceAppUserModelId; title = $p.Title; artist = $p.Artist; album = $p.AlbumTitle
        status = [string]$pb.PlaybackStatus
        position = $tl.Position.TotalSeconds; duration = $tl.EndTime.TotalSeconds
        updated = $tl.LastUpdatedTime.ToUnixTimeMilliseconds(); key = $key
      }
      if ($key -ne $lastKey -and $p.Thumbnail) {
        $stream = Await ($p.Thumbnail.OpenReadAsync()) ([Windows.Storage.Streams.IRandomAccessStreamWithContentType])
        $size = [uint32]$stream.Size
        if ($size -gt 0 -and $size -lt 2MB) {
          $reader = New-Object Windows.Storage.Streams.DataReader($stream.GetInputStreamAt(0))
          $null = Await ($reader.LoadAsync($size)) ([uint32])
          $bytes = New-Object byte[] $size
          $reader.ReadBytes($bytes)
          $out.cover = [Convert]::ToBase64String($bytes)
          $out.coverType = $stream.ContentType
        }
        $stream.Dispose()
      }
      $lastKey = $key
    }
  } catch { $out = @{ error = $_.Exception.Message } }
  [Console]::Out.WriteLine(($out | ConvertTo-Json -Compress))
  [Console]::Out.Flush()
  Start-Sleep -Milliseconds 1000
}
`;

const encodedScript = () => Buffer.from(SCRIPT, 'utf16le').toString('base64');

/** Paroles LRC -> [{ t (secondes), text }] dans l'ordre. */
function parseLrc(lrc) {
  const lines = [];
  for (const raw of lrc.split(/\r?\n/)) {
    const tags = [...raw.matchAll(/\[(\d+):(\d+(?:\.\d+)?)\]/g)];
    if (tags.length === 0) continue;
    const text = raw.replace(/\[[^\]]*\]/g, '').trim();
    for (const tag of tags) lines.push({ t: Number(tag[1]) * 60 + Number(tag[2]), text });
  }
  return lines.sort((a, b) => a.t - b.t);
}

class MediaWatcher {
  #child = null;
  #onUpdate;
  #fetch;
  #track = null;
  #cover = null;
  #lyrics = new Map(); // clé -> { lines } | { none: true }
  #wanted = false;
  #restartTimer = null;

  constructor({ onUpdate, fetchImpl }) {
    this.#onUpdate = onUpdate;
    this.#fetch = fetchImpl;
  }

  start() {
    this.#wanted = true;
    if (this.#child) return;
    clearTimeout(this.#restartTimer);
    const child = spawn('powershell.exe', ['-NoProfile', '-NonInteractive', '-ExecutionPolicy', 'Bypass', '-EncodedCommand', encodedScript()], { windowsHide: true, stdio: ['ignore', 'pipe', 'pipe'] });
    this.#child = child;
    readline.createInterface({ input: child.stdout }).on('line', (line) => this.#onLine(line));
    let stderr = '';
    child.stderr.on('data', (d) => { stderr += d; });
    child.on('exit', (code) => {
      this.#child = null;
      if (!this.#wanted) return;
      // PowerShell s'est arrêté tout seul (rare) : on le relance, et l'erreur part dans les logs.
      console.error('[Prisme] lecteur multimédia arrêté', code, stderr.slice(0, 500));
      this.#restartTimer = setTimeout(() => this.start(), RESTART_DELAY_MS);
    });
  }

  stop() {
    this.#wanted = false;
    clearTimeout(this.#restartTimer);
    this.#child?.kill();
    this.#child = null;
  }

  #onLine(line) {
    let data;
    try {
      data = JSON.parse(line);
    } catch {
      return;
    }
    if (data.error || data.none || !data.title) {
      this.#track = null;
      this.#onUpdate(this.current());
      return;
    }
    const changed = this.#track?.key !== data.key;
    if (data.cover) this.#cover = `data:${data.coverType || 'image/jpeg'};base64,${data.cover}`;
    else if (changed) this.#cover = null;
    this.#track = {
      key: data.key,
      app: data.app,
      title: data.title,
      artist: data.artist,
      album: data.album,
      playing: data.status === 'Playing',
      position: data.position,
      duration: data.duration,
      updated: data.updated,
      at: Date.now(),
    };
    if (changed) this.#loadLyrics(this.#track);
    this.#onUpdate(this.current());
  }

  async #loadLyrics(track) {
    if (this.#lyrics.has(track.key)) return;
    this.#lyrics.set(track.key, { loading: true });
    try {
      const url = `${LRCLIB_SEARCH}?${new URLSearchParams({ track_name: track.title, artist_name: track.artist })}`;
      const response = await this.#fetch(url, { headers: { 'User-Agent': USER_AGENT } });
      if (!response.ok) throw new Error(`LRCLIB ${response.status}`);
      const results = (await response.json()).filter((r) => r.syncedLyrics);
      results.sort((a, b) => Math.abs(a.duration - track.duration) - Math.abs(b.duration - track.duration));
      const best = results.find((r) => !track.duration || Math.abs(r.duration - track.duration) <= DURATION_TOLERANCE_S) ?? null;
      this.#lyrics.set(track.key, best ? { lines: parseLrc(best.syncedLyrics) } : { none: true });
    } catch (error) {
      this.#lyrics.set(track.key, { none: true, error: error.message });
    }
    if (this.#track?.key === track.key) this.#onUpdate(this.current());
  }

  current() {
    if (!this.#track) return { track: null };
    return { track: this.#track, cover: this.#cover, lyrics: this.#lyrics.get(this.#track.key) ?? { loading: true } };
  }
}

module.exports = { MediaWatcher, parseLrc, encodedScript };

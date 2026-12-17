'use strict';

// Fonctions Windows appelées directement via koffi (aucune compilation). Les structures Win32 sont
// lues et écrites octet par octet dans des Buffer, avec les offsets x64 indiqués à côté.

const koffi = require('koffi');

if (process.platform !== 'win32') throw new Error('Prisme ne tourne que sous Windows.');

const user32 = koffi.load('user32.dll');
const kernel32 = koffi.load('kernel32.dll');
const gdi32 = koffi.load('gdi32.dll');

const EnumWindowsProc = koffi.proto('int __stdcall EnumWindowsProc(void *hwnd, intptr_t lParam)');

const fn = {
  GetForegroundWindow: user32.func('void * __stdcall GetForegroundWindow()'),
  GetWindowThreadProcessId: user32.func('uint32_t __stdcall GetWindowThreadProcessId(void *hwnd, void *pid)'),
  EnumWindows: user32.func('int __stdcall EnumWindows(EnumWindowsProc *cb, intptr_t lParam)'),
  IsWindowVisible: user32.func('int __stdcall IsWindowVisible(void *hwnd)'),
  GetWindowTextLengthW: user32.func('int __stdcall GetWindowTextLengthW(void *hwnd)'),
  PostMessageW: user32.func('int __stdcall PostMessageW(void *hwnd, uint32_t msg, uintptr_t wParam, intptr_t lParam)'),
  GetAsyncKeyState: user32.func('int16_t __stdcall GetAsyncKeyState(int vKey)'),
  SystemParametersInfoW: user32.func('int __stdcall SystemParametersInfoW(uint32_t action, uint32_t uiParam, void *pvParam, uint32_t winIni)'),

  OpenProcess: kernel32.func('void * __stdcall OpenProcess(uint32_t access, int inherit, uint32_t pid)'),
  CloseHandle: kernel32.func('int __stdcall CloseHandle(void *handle)'),
  QueryFullProcessImageNameW: kernel32.func('int __stdcall QueryFullProcessImageNameW(void *process, uint32_t flags, void *name, void *size)'),
  GetPriorityClass: kernel32.func('uint32_t __stdcall GetPriorityClass(void *process)'),
  SetPriorityClass: kernel32.func('int __stdcall SetPriorityClass(void *process, uint32_t priority)'),
  K32GetProcessMemoryInfo: kernel32.func('int __stdcall K32GetProcessMemoryInfo(void *process, void *counters, uint32_t cb)'),
  CreateToolhelp32Snapshot: kernel32.func('void * __stdcall CreateToolhelp32Snapshot(uint32_t flags, uint32_t pid)'),
  Process32FirstW: kernel32.func('int __stdcall Process32FirstW(void *snapshot, void *entry)'),
  Process32NextW: kernel32.func('int __stdcall Process32NextW(void *snapshot, void *entry)'),
  GetLastError: kernel32.func('uint32_t __stdcall GetLastError()'),

  CreateDCW: gdi32.func('void * __stdcall CreateDCW(str16 driver, str16 device, void *output, void *initData)'),
  DeleteDC: gdi32.func('int __stdcall DeleteDC(void *hdc)'),
  GetDeviceGammaRamp: gdi32.func('int __stdcall GetDeviceGammaRamp(void *hdc, void *ramp)'),
  SetDeviceGammaRamp: gdi32.func('int __stdcall SetDeviceGammaRamp(void *hdc, void *ramp)'),
};

const INVALID_HANDLE_VALUE = -1;

function readWString(buffer, offset, maxChars) {
  const text = buffer.toString('utf16le', offset, offset + maxChars * 2);
  const end = text.indexOf('\0');
  return end === -1 ? text : text.slice(0, end);
}

function isInvalidHandle(handle) {
  return !handle || koffi.address(handle) === BigInt.asUintN(64, BigInt(INVALID_HANDLE_VALUE));
}

module.exports = { koffi, fn, EnumWindowsProc, readWString, isInvalidHandle };

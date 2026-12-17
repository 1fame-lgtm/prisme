'use strict';

// Rapports de manette, sans aucun accès au matériel (testable tel quel) :
// - lecture des rapports HID DualShock 4 et DualSense (USB et Bluetooth) vers un état commun ;
// - fabrication des rapports de la manette virtuelle (Xbox 360 ou DualShock 4) sans les touches coupées.

const { BIT } = require('../src/shared/pad-buttons');

const CENTER = 128;
// Croix directionnelle : chapeau 0..7 (haut, haut-droite, ... ), 8 = relâchée
const HAT = [
  ['up'], ['up', 'right'], ['right'], ['down', 'right'], ['down'], ['down', 'left'], ['left'], ['up', 'left'],
];

function hatMask(hat) {
  let mask = 0;
  for (const id of HAT[hat] ?? []) mask |= BIT[id];
  return mask;
}

function faceAndShoulders(b0, b1) {
  let mask = hatMask(b0 & 0x0f);
  if (b0 & 0x10) mask |= BIT.square;
  if (b0 & 0x20) mask |= BIT.cross;
  if (b0 & 0x40) mask |= BIT.circle;
  if (b0 & 0x80) mask |= BIT.triangle;
  if (b1 & 0x01) mask |= BIT.l1;
  if (b1 & 0x02) mask |= BIT.r1;
  if (b1 & 0x04) mask |= BIT.l2;
  if (b1 & 0x08) mask |= BIT.r2;
  if (b1 & 0x10) mask |= BIT.share;
  if (b1 & 0x20) mask |= BIT.options;
  if (b1 & 0x40) mask |= BIT.l3;
  if (b1 & 0x80) mask |= BIT.r3;
  return mask;
}

const state = (mask, lx, ly, rx, ry, l2, r2, battery = null, charging = null) => ({ mask: mask >>> 0, lx, ly, rx, ry, l2, r2, battery, charging });

/**
 * DualShock 4 : rapport 0x01 (USB, ou Bluetooth simple) ou 0x11 (Bluetooth complet).
 * @returns {null | {mask, lx, ly, rx, ry, l2, r2, battery, charging}}
 */
function parseDs4(buf, length = buf.length) {
  let o;
  if (buf[0] === 0x01 && length >= 10) o = 1;
  else if (buf[0] === 0x11 && length >= 12) o = 3;
  else return null;
  let mask = faceAndShoulders(buf[o + 4], buf[o + 5]);
  const b2 = buf[o + 6];
  if (b2 & 0x01) mask |= BIT.ps;
  if (b2 & 0x02) mask |= BIT.touchpad;
  let battery = null;
  let charging = null;
  if (length >= o + 30) {
    const status = buf[o + 29];
    charging = (status & 0x10) !== 0;
    battery = Math.min(100, (status & 0x0f) * (charging ? 9 : 10));
  }
  return state(mask, buf[o], buf[o + 1], buf[o + 2], buf[o + 3], buf[o + 7], buf[o + 8], battery, charging);
}

/** DualSense / DualSense Edge : rapport 0x01 (USB) ou 0x31 (Bluetooth) ; 0x01 court = format DS4. */
function parseDualSense(buf, length = buf.length) {
  if (buf[0] === 0x01 && length < 20) return parseDs4(buf, length);
  let o;
  if (buf[0] === 0x01) o = 1;
  else if (buf[0] === 0x31 && length >= 12) o = 2;
  else return null;
  let mask = faceAndShoulders(buf[o + 7], buf[o + 8]);
  const b2 = buf[o + 9];
  if (b2 & 0x01) mask |= BIT.ps;
  if (b2 & 0x02) mask |= BIT.touchpad;
  if (b2 & 0x04) mask |= BIT.mute;
  if (b2 & 0x10) mask |= BIT.fnl;
  if (b2 & 0x20) mask |= BIT.fnr;
  if (b2 & 0x40) mask |= BIT.pl;
  if (b2 & 0x80) mask |= BIT.pr;
  let battery = null;
  let charging = null;
  if (length >= o + 53) {
    const status = buf[o + 52];
    battery = Math.min(100, (status & 0x0f) * 10);
    charging = (status >> 4) === 1;
  }
  return state(mask, buf[o], buf[o + 1], buf[o + 2], buf[o + 3], buf[o + 4], buf[o + 5], battery, charging);
}

const PARSERS = { ds4: parseDs4, dualsense: parseDualSense };

/** Coupe les touches choisies : bits à zéro, gâchettes à zéro. */
function applyMask(s, disabled) {
  const out = { ...s, mask: (s.mask & ~disabled) >>> 0 };
  if (disabled & BIT.l2) out.l2 = 0;
  if (disabled & BIT.r2) out.r2 = 0;
  return out;
}

// ---------- manette virtuelle Xbox 360 (XUSB_REPORT, 12 octets) ----------

const XUSB = {
  up: 0x0001, down: 0x0002, left: 0x0004, right: 0x0008, options: 0x0010, share: 0x0020, touchpad: 0x0020,
  l3: 0x0040, r3: 0x0080, l1: 0x0100, r1: 0x0200, ps: 0x0400, cross: 0x1000, circle: 0x2000, square: 0x4000, triangle: 0x8000,
};

// 0..255 (128 au centre) vers -32768..32767 ; l'axe vertical est inversé (haut = positif chez Xbox).
const axis = (v) => Math.max(-32768, Math.min(32767, Math.round((v / 255) * 65535 - 32768)));
const axisInverted = (v) => axis(255 - v);

function xusbReport(s, out = Buffer.alloc(12)) {
  let buttons = 0;
  for (const [id, bit] of Object.entries(XUSB)) if (s.mask & BIT[id]) buttons |= bit;
  out.writeUInt16LE(buttons, 0);
  out.writeUInt8(s.l2, 2);
  out.writeUInt8(s.r2, 3);
  out.writeInt16LE(axis(s.lx), 4);
  out.writeInt16LE(axisInverted(s.ly), 6);
  out.writeInt16LE(axis(s.rx), 8);
  out.writeInt16LE(axisInverted(s.ry), 10);
  return out;
}

// ---------- manette virtuelle DualShock 4 (DS4_REPORT, 9 octets utiles + 1 d'alignement) ----------

const DS4_BUTTONS = {
  square: 1 << 4, cross: 1 << 5, circle: 1 << 6, triangle: 1 << 7, l1: 1 << 8, r1: 1 << 9, l2: 1 << 10, r2: 1 << 11,
  share: 1 << 12, options: 1 << 13, l3: 1 << 14, r3: 1 << 15,
};
const DPAD_NONE = 8;

function hatFrom(mask) {
  const up = (mask & BIT.up) !== 0;
  const down = (mask & BIT.down) !== 0;
  const left = (mask & BIT.left) !== 0;
  const right = (mask & BIT.right) !== 0;
  if (up && right) return 1;
  if (down && right) return 3;
  if (down && left) return 5;
  if (up && left) return 7;
  if (up) return 0;
  if (right) return 2;
  if (down) return 4;
  if (left) return 6;
  return DPAD_NONE;
}

function ds4Report(s, out = Buffer.alloc(10)) {
  let buttons = hatFrom(s.mask);
  for (const [id, bit] of Object.entries(DS4_BUTTONS)) if (s.mask & BIT[id]) buttons |= bit;
  let special = 0;
  if (s.mask & BIT.ps) special |= 1;
  if (s.mask & BIT.touchpad) special |= 2;
  out.writeUInt8(s.lx, 0);
  out.writeUInt8(s.ly, 1);
  out.writeUInt8(s.rx, 2);
  out.writeUInt8(s.ry, 3);
  out.writeUInt16LE(buttons, 4);
  out.writeUInt8(special, 6);
  out.writeUInt8(s.l2, 7);
  out.writeUInt8(s.r2, 8);
  out.writeUInt8(0, 9);
  return out;
}

const NEUTRAL = Object.freeze(state(0, CENTER, CENTER, CENTER, CENTER, 0, 0));

module.exports = { PARSERS, parseDs4, parseDualSense, applyMask, xusbReport, ds4Report, axis, hatFrom, NEUTRAL };

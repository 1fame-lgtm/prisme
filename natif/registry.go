//go:build windows

package main

// Registre (repris de lib/registry.js). Prisme n'écrit que dans le registre de l'utilisateur (HKCU).
// Une valeur = { type, data } ou nil si elle n'existe pas : dword -> nombre, sz / expand -> texte,
// binary -> texte hexadécimal. En test, regTestRoot redirige toutes les écritures HKCU vers une branche jetable.

import (
	"encoding/hex"
	"fmt"
	"strings"
	"unicode/utf16"
	"unsafe"
)

var (
	pRegGetValueW       = advapi32.NewProc("RegGetValueW")
	pRegSetKeyValueW    = advapi32.NewProc("RegSetKeyValueW")
	pRegDeleteKeyValueW = advapi32.NewProc("RegDeleteKeyValueW")
	pRegOpenKeyExW      = advapi32.NewProc("RegOpenKeyExW")
	pRegEnumValueW      = advapi32.NewProc("RegEnumValueW")
	pRegCloseKey        = advapi32.NewProc("RegCloseKey")
	pRegDeleteTreeW     = advapi32.NewProc("RegDeleteTreeW")
)

const (
	hkeyCurrentUser  = uintptr(0x80000001)
	hkeyLocalMachine = uintptr(0x80000002)
	regSZ            = 1
	regExpand        = 2
	regBinary        = 3
	regDword         = 4
)

// Valeur de registre au même format JSON que l'ancienne version (sauvegardes compatibles).
type RegValue struct {
	Type string `json:"type"`
	Data any    `json:"data"`
}

type RegEntry struct {
	Name string
	RegValue
}

var regTestRoot = ""

func regResolve(path string) (root uintptr, sub, rootName string, err error) {
	parts := strings.SplitN(path, `\`, 2)
	rootName = parts[0]
	if len(parts) == 2 {
		sub = parts[1]
	}
	switch rootName {
	case "HKCU":
		root = hkeyCurrentUser
		if regTestRoot != "" {
			sub = regTestRoot + `\` + sub
		}
	case "HKLM":
		root = hkeyLocalMachine
	default:
		err = fmt.Errorf("Racine de registre inconnue : %s", rootName)
	}
	return
}

func regFail(code uintptr, what, path string) error {
	return fmt.Errorf("Registre : %s « %s » a échoué (code %d).", what, path, code)
}

func decodeRegValue(typ uint32, data []byte) RegValue {
	switch typ {
	case regDword:
		if len(data) >= 4 {
			return RegValue{"dword", float64(le32(data, 0))}
		}
		return RegValue{"dword", 0.0}
	case regSZ, regExpand:
		u := make([]uint16, len(data)/2)
		for i := range u {
			u[i] = uint16(data[i*2]) | uint16(data[i*2+1])<<8
		}
		for len(u) > 0 && u[len(u)-1] == 0 {
			u = u[:len(u)-1]
		}
		name := "sz"
		if typ == regExpand {
			name = "expand"
		}
		return RegValue{name, string(utf16.Decode(u))}
	case regBinary:
		return RegValue{"binary", hex.EncodeToString(data)}
	default:
		return RegValue{fmt.Sprintf("raw%d", typ), hex.EncodeToString(data)}
	}
}

func encodeRegValue(v RegValue) (uint32, []byte, error) {
	switch v.Type {
	case "dword":
		n, _ := v.Data.(float64)
		b := make([]byte, 4)
		put32(b, 0, uint32(int64(n)))
		return regDword, b, nil
	case "sz", "expand":
		s, _ := v.Data.(string)
		u := utf16.Encode([]rune(s + "\x00"))
		b := make([]byte, len(u)*2)
		for i, c := range u {
			b[i*2] = byte(c)
			b[i*2+1] = byte(c >> 8)
		}
		if v.Type == "expand" {
			return regExpand, b, nil
		}
		return regSZ, b, nil
	case "binary":
		s, _ := v.Data.(string)
		b, err := hex.DecodeString(s)
		if err != nil {
			return 0, nil, fmt.Errorf("Valeur binaire invalide.")
		}
		return regBinary, b, nil
	}
	return 0, nil, fmt.Errorf("Type de valeur non géré : %s", v.Type)
}

func regRead(path, name string) (*RegValue, error) {
	root, sub, _, err := regResolve(path)
	if err != nil {
		return nil, err
	}
	data := make([]byte, 65536)
	size := uint32(len(data))
	var typ uint32
	r, _, _ := pRegGetValueW.Call(root, uintptr(unsafe.Pointer(u16(sub))), uintptr(unsafe.Pointer(u16(name))), 0xffff|0x10000000, uintptr(unsafe.Pointer(&typ)), uintptr(unsafe.Pointer(&data[0])), uintptr(unsafe.Pointer(&size)))
	if r == 2 { // ERROR_FILE_NOT_FOUND
		return nil, nil
	}
	if r != 0 {
		return nil, regFail(r, "lecture de", path+`\`+name)
	}
	v := decodeRegValue(typ, data[:size])
	return &v, nil
}

func regWrite(path, name string, v RegValue) error {
	root, sub, rootName, err := regResolve(path)
	if err != nil {
		return err
	}
	if rootName != "HKCU" {
		return fmt.Errorf("Prisme n'écrit que dans le registre de l'utilisateur.")
	}
	typ, data, err := encodeRegValue(v)
	if err != nil {
		return err
	}
	var p uintptr
	if len(data) > 0 {
		p = uintptr(unsafe.Pointer(&data[0]))
	}
	r, _, _ := pRegSetKeyValueW.Call(root, uintptr(unsafe.Pointer(u16(sub))), uintptr(unsafe.Pointer(u16(name))), uintptr(typ), p, uintptr(len(data)))
	if r != 0 {
		return regFail(r, "écriture de", path+`\`+name)
	}
	return nil
}

func regRemove(path, name string) error {
	root, sub, rootName, err := regResolve(path)
	if err != nil {
		return err
	}
	if rootName != "HKCU" {
		return fmt.Errorf("Prisme n'écrit que dans le registre de l'utilisateur.")
	}
	r, _, _ := pRegDeleteKeyValueW.Call(root, uintptr(unsafe.Pointer(u16(sub))), uintptr(unsafe.Pointer(u16(name))))
	if r != 0 && r != 2 {
		return regFail(r, "suppression de", path+`\`+name)
	}
	return nil
}

// Remet une valeur exactement comme elle était (nil = elle n'existait pas).
func regRestore(path, name string, v *RegValue) error {
	if v == nil {
		return regRemove(path, name)
	}
	return regWrite(path, name, *v)
}

// Toutes les valeurs d'une clé. Clé absente -> liste vide.
func regList(path string) ([]RegEntry, error) {
	root, sub, _, err := regResolve(path)
	if err != nil {
		return nil, err
	}
	var key uintptr
	r, _, _ := pRegOpenKeyExW.Call(root, uintptr(unsafe.Pointer(u16(sub))), 0, 0x20019, uintptr(unsafe.Pointer(&key)))
	if r == 2 {
		return nil, nil
	}
	if r != 0 {
		return nil, regFail(r, "ouverture de", path)
	}
	defer pRegCloseKey.Call(key)
	var out []RegEntry
	name := make([]uint16, 16384)
	data := make([]byte, 65536)
	for index := uint32(0); ; index++ {
		nameLen := uint32(len(name))
		dataSize := uint32(len(data))
		var typ uint32
		r, _, _ := pRegEnumValueW.Call(key, uintptr(index), uintptr(unsafe.Pointer(&name[0])), uintptr(unsafe.Pointer(&nameLen)), 0, uintptr(unsafe.Pointer(&typ)), uintptr(unsafe.Pointer(&data[0])), uintptr(unsafe.Pointer(&dataSize)))
		if r == 259 { // ERROR_NO_MORE_ITEMS
			break
		}
		if r == 234 { // valeur géante : jamais une entrée de démarrage
			continue
		}
		if r != 0 {
			return nil, regFail(r, "lecture de", path)
		}
		out = append(out, RegEntry{Name: string(utf16.Decode(name[:nameLen])), RegValue: decodeRegValue(typ, data[:dataSize])})
	}
	return out, nil
}

// Uniquement pour les tests : efface la branche jetable.
func regDeleteTestRoot() error {
	if regTestRoot == "" {
		return fmt.Errorf("Pas de branche de test.")
	}
	r, _, _ := pRegDeleteTreeW.Call(hkeyCurrentUser, uintptr(unsafe.Pointer(u16(regTestRoot))))
	if r != 0 && r != 2 {
		return regFail(r, "suppression de", regTestRoot)
	}
	return nil
}

func regDataString(v *RegValue) string {
	if v == nil {
		return ""
	}
	s, _ := v.Data.(string)
	return s
}

package main

import (
	"encoding/binary"
	"fmt"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	wlanapi       = windows.NewLazySystemDLL("wlanapi.dll")
	pWlanOpen     = wlanapi.NewProc("WlanOpenHandle")
	pWlanClose    = wlanapi.NewProc("WlanCloseHandle")
	pWlanEnum     = wlanapi.NewProc("WlanEnumInterfaces")
	pWlanQuery    = wlanapi.NewProc("WlanQueryInterface")
	pWlanFree     = wlanapi.NewProc("WlanFreeMemory")
	weakWifi      = 50 // percent; below it a drive is slow or drops
	wlanConnected = uint32(1)
)

// wifiSignal gives the strength of this PC's Wi-Fi in percent, and false when
// it isn't on Wi-Fi or Windows doesn't say.
func wifiSignal() (int, bool) {
	if pWlanOpen.Find() != nil { // some editions of Windows come without it
		return 0, false
	}
	var version uint32
	var h uintptr
	if r, _, _ := pWlanOpen.Call(2, 0, uintptr(unsafe.Pointer(&version)), uintptr(unsafe.Pointer(&h))); r != 0 {
		return 0, false
	}
	defer pWlanClose.Call(h, 0)
	var list unsafe.Pointer
	if r, _, _ := pWlanEnum.Call(h, 0, uintptr(unsafe.Pointer(&list))); r != 0 {
		return 0, false
	}
	defer pWlanFree.Call(uintptr(list))
	// WLAN_INTERFACE_INFO_LIST: two counters, then a GUID, a name and a state for each.
	const head, each, stateAt = 8, 532, 528
	for i := range int(*(*uint32)(list)) {
		one := unsafe.Add(list, head+i*each)
		if *(*uint32)(unsafe.Add(one, stateAt)) != wlanConnected {
			continue
		}
		var size uint32
		var data unsafe.Pointer
		const currentConnection = 7
		r, _, _ := pWlanQuery.Call(h, uintptr(one), currentConnection, 0,
			uintptr(unsafe.Pointer(&size)), uintptr(unsafe.Pointer(&data)), 0)
		if r != 0 {
			continue
		}
		q, ok := signalQuality(unsafe.Slice((*byte)(data), size))
		pWlanFree.Call(uintptr(data))
		if ok {
			return q, true
		}
	}
	return 0, false
}

// signalQuality reads wlanSignalQuality out of a WLAN_CONNECTION_ATTRIBUTES.
func signalQuality(b []byte) (int, bool) {
	const at = 576
	if len(b) < at+4 {
		return 0, false
	}
	q := binary.LittleEndian.Uint32(b[at:])
	return int(q), q <= 100
}

// wifiNote says that this PC's Wi-Fi is the likely cause of a slow or lost
// drive, and nothing when it isn't.
func wifiNote(percent int, known bool) string {
	if !known || percent >= weakWifi {
		return ""
	}
	return fmt.Sprintf("This PC's Wi-Fi is weak (%d%%), so the drive can be slow or drop. Move closer to the router or use a cable.", percent)
}

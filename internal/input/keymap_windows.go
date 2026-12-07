//go:build windows

package input

const (
	hidPause   = 0x48
	hidNumLock = 0x53
	hidPrtSc   = 0x46
	hidRShift  = 0xE5

	vkPause    = 0x13
	vkSnapshot = 0x2C
	vkNumLock  = 0x90
	vkRShift   = 0xA1
)

var (
	scToHID = map[uint16]uint16{}
	hidToSC = map[uint16]scEntry{}
)

func init() {
	for _, e := range scTable {
		k := e.sc
		if e.ext {
			k |= 0x100
		}
		scToHID[k] = e.hid
		hidToSC[e.hid] = e
	}
}

// toHID translates a low level keyboard hook event. Returns 0 if unknown.
func toHID(vk, scan uint32, ext bool) uint16 {
	// Keys whose hook scancode/extended flag is unreliable.
	switch vk {
	case vkPause:
		return hidPause
	case vkNumLock:
		return hidNumLock
	case vkRShift:
		return hidRShift
	case vkSnapshot:
		return hidPrtSc
	}
	if scan == 0 {
		r, _, _ := procMapVirtualKey.Call(uintptr(vk), 0)
		scan = uint32(r)
	}
	k := uint16(scan & 0xff)
	if ext {
		k |= 0x100
	}
	return scToHID[k]
}

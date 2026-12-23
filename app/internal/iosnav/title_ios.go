package iosnav

/*
#include <stdlib.h>
#include <stdint.h>
uint64_t picoDrawerInsets(void);
void picoDrawerBars(float progress);
void picoTabLabel(int index, const char *label);
*/
import "C"
import "unsafe"

func SetTabLabel(index int, label string) {
	value := C.CString(label)
	defer C.free(unsafe.Pointer(value))
	C.picoTabLabel(C.int(index), value)
}

func SetDrawerProgress(progress float32) {
	C.picoDrawerBars(C.float(progress))
}

func DrawerInsets(top, bottom float32) (float32, float32) {
	if edges := uint64(C.picoDrawerInsets()); edges != 0 {
		return float32(edges >> 32), float32(uint32(edges))
	}
	return top, bottom
}

package local

import "golang.org/x/sys/windows"

func freeSpace(path string) (int64, error) {
	p, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return 0, err
	}
	var size uint64
	if err = windows.GetDiskFreeSpaceEx(p, &size, nil, nil); err != nil {
		return 0, err
	}
	return int64(size), nil
}

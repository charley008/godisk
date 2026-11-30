package windows

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"sync"
	"unicode/utf16"
	"unsafe"

	"goDisk/internal/domain"
	win "golang.org/x/sys/windows"
)

const (
	usbNVMeRealtek    = "Realtek"
	usbNVMeASMedia    = "ASMedia"
	usbNVMeJMicron    = "JMicron"
	usbSATThenJMicron = "SAT/JMicron"

	scsiDataOut = 0
	scsiDataIn  = 1
	scsiNoData  = 2
)

func usbBridge(instance uint32) string {
	for range 16 {
		var id [512]uint16
		status, _, _ := cmDeviceID.Call(uintptr(instance), uintptr(unsafe.Pointer(&id[0])), uintptr(len(id)), 0)
		if status == 0 {
			bus, device, _ := strings.Cut(strings.ToUpper(win.UTF16ToString(id[:])), `\`)
			if bus == "USB" {
				hardwareID, _, _ := strings.Cut(device, `\`)
				if _, _, composite := strings.Cut(hardwareID, "&MI_"); !composite {
					return usbNVMeBridge(hardwareID, func() string { return usbRevision(instance) })
				}
			}
		}
		var parent uint32
		status, _, _ = cmParent.Call(uintptr(unsafe.Pointer(&parent)), uintptr(instance), 0)
		if status != 0 || parent == instance {
			break
		}
		instance = parent
	}
	return ""
}

func usbRevision(instance uint32) string {
	// DEVPKEY_Device_HardwareIds reports the USB device release number (bcdDevice).
	key := struct {
		GUID win.GUID
		ID   uint32
	}{win.GUID{Data1: 0xa45c254e, Data2: 0xdf1c, Data3: 0x4efd, Data4: [8]byte{0x80, 0x20, 0x67, 0xd1, 0x46, 0xa8, 0x50, 0xe0}}, 3}
	var ids [512]uint16
	var valueType uint32
	size := uint32(unsafe.Sizeof(ids))
	status, _, _ := cmDeviceProperty.Call(uintptr(instance), uintptr(unsafe.Pointer(&key)),
		uintptr(unsafe.Pointer(&valueType)), uintptr(unsafe.Pointer(&ids[0])), uintptr(unsafe.Pointer(&size)), 0)
	if status != 0 || win.DEVPROPTYPE(valueType) != win.DEVPROP_TYPE_STRING_LIST || size > uint32(unsafe.Sizeof(ids)) {
		return ""
	}
	for _, id := range strings.Split(string(utf16.Decode(ids[:size/2])), "\x00") {
		if _, revision, ok := strings.Cut(strings.ToUpper(id), "&REV_"); ok && len(revision) == 4 {
			return revision
		}
	}
	return ""
}

// IDs are based on the smartmontools drive database. Some IDs are shared by
// unrelated devices, so match their revisions before sending a vendor command.
func usbNVMeBridge(id string, revision func() string) string {
	switch strings.TrimPrefix(strings.Replace(id, "&PID_", ":", 1), "VID_") {
	case "0BDA:9210", "0DD8:9210", "0BDA:9220", "2EB9:9211", "1DE1:E101", "2174:7010", "21C4:B083":
		return usbNVMeRealtek
	case "0411:039D", "04E8:4001", "04E8:61FB", "0634:5603", "0634:5607", "0781:55AE", "0781:55AF", "0781:55BB",
		"0B05:1932", "0BC2:AA1A", "1058:266E", "14B0:020B", "174C:2362", "174C:2364", "174C:2463", "1E91:DE79":
		return usbNVMeASMedia
	case "04E8:61FD":
		if revision() == "0100" {
			return usbNVMeASMedia
		}
	case "152D:0581":
		return usbSATThenJMicron
	case "152D:A581", "152D:B581", "21C4:0003", "21C4:0030", "21C4:B06A", "30DE:1000":
		return usbNVMeJMicron
	case "152D:0583":
		if revision() == "0213" {
			return usbNVMeJMicron
		}
	case "152D:A583":
		if revision() == "0214" {
			return usbNVMeJMicron
		}
	}
	return ""
}

func readUSBHealth(ctx context.Context, disk domain.Disk) (domain.Health, error) {
	if err := ctx.Err(); err != nil {
		return domain.Health{}, err
	}
	h, err := open(disk.Path, win.GENERIC_READ|win.GENERIC_WRITE, shareDisk, 0)
	if err != nil {
		return domain.Health{}, fmt.Errorf("打开 USB SMART 透传句柄: %w", err)
	}
	defer win.CloseHandle(h)

	command := func(cdb []byte, direction byte, data []byte) (scsiReply, error) {
		return scsiPassThrough(h, cdb, direction, data)
	}
	return collectUSBHealth(ctx, disk.USBBridge, command)
}

// Keep each JMicron command, its data transfer and completion together, even
// when selecting a device overlaps the background health refresh.
var jmicronHealth sync.Mutex

func collectUSBHealth(ctx context.Context, bridge string, command scsiCommand) (domain.Health, error) {
	if bridge == usbNVMeJMicron || bridge == usbSATThenJMicron {
		jmicronHealth.Lock()
		defer jmicronHealth.Unlock()
	}
	if bridge == "" {
		report, err := readSAT(ctx, command)
		if err != nil {
			return report, fmt.Errorf("USB 设备未返回可用的 SATA SMART 数据: %w", err)
		}
		return report, nil
	}
	readNVMe := func(ctx context.Context, command scsiCommand) (domain.Health, error) {
		return readUSBNVMe(ctx, bridge, command)
	}
	first, second := readNVMe, readSAT
	if bridge == usbSATThenJMicron {
		first, second = second, first
		bridge = usbNVMeJMicron
	}
	var failures error
	for _, collect := range []func(context.Context, scsiCommand) (domain.Health, error){first, second} {
		if err := ctx.Err(); err != nil {
			return domain.Health{}, err
		}
		report, err := collect(ctx, command)
		if err == nil || report.Protocol == "ATA" || errors.Is(err, win.ERROR_ACCESS_DENIED) {
			return report, err
		}
		failures = errors.Join(failures, err)
	}
	return domain.Health{}, fmt.Errorf("USB %s 透传未返回可用的 SMART 数据: %w", bridge, failures)
}

type scsiCommand func(cdb []byte, direction byte, data []byte) (scsiReply, error)

type scsiReply struct {
	status byte
	sense  []byte
}

func (r scsiReply) check() error {
	if r.status != 0 {
		return fmt.Errorf("SCSI 状态 0x%02X，sense %X", r.status, r.sense)
	}
	return nil
}

func scsiPassThrough(h win.Handle, cdb []byte, direction byte, data []byte) (scsiReply, error) {
	const (
		ioctl      = 0x0004d004 // IOCTL_SCSI_PASS_THROUGH.
		header     = 56         // sizeof(SCSI_PASS_THROUGH) on Windows AMD64.
		senseSize  = 32
		dataOffset = 96
	)
	buf := make([]byte, dataOffset+len(data))
	binary.LittleEndian.PutUint16(buf, header)
	buf[6], buf[7], buf[8] = byte(len(cdb)), senseSize, direction
	binary.LittleEndian.PutUint32(buf[12:], uint32(len(data)))
	binary.LittleEndian.PutUint32(buf[16:], 2) // Timeout in seconds.
	if len(data) != 0 {
		binary.LittleEndian.PutUint64(buf[24:], dataOffset)
	}
	binary.LittleEndian.PutUint32(buf[32:], header)
	copy(buf[36:52], cdb)
	if direction == scsiDataOut {
		copy(buf[dataOffset:], data)
	}
	n, err := query(h, ioctl, buf, buf)
	if err != nil {
		return scsiReply{}, err
	}
	if n < header || n > len(buf) {
		return scsiReply{}, fmt.Errorf("SCSI 返回长度无效 (%d 字节)", n)
	}
	senseEnd := min(n, header+min(senseSize, int(buf[7])))
	reply := scsiReply{status: buf[2], sense: buf[header:senseEnd]}
	if direction == scsiDataIn {
		length := binary.LittleEndian.Uint32(buf[12:])
		if n == len(buf) && length == uint32(len(data)) {
			copy(data, buf[dataOffset:])
		} else if reply.status == 0 {
			return scsiReply{}, fmt.Errorf("SCSI 数据返回长度不足 (%d 字节)", length)
		}
	}
	return reply, nil
}

package windows

import (
	"context"
	"encoding/binary"
	"slices"
	"testing"
)

func TestUSBNVMeBridgeRevisions(t *testing.T) {
	for _, tc := range []struct{ id, revision, want string }{
		{"VID_0BDA&PID_9210", "F001", usbNVMeRealtek},
		{"VID_174C&PID_2463", "", usbNVMeASMedia},
		{"VID_04E8&PID_61FD", "0100", usbNVMeASMedia},
		{"VID_04E8&PID_61FD", "0005", ""},
		{"VID_152D&PID_0583", "0213", usbNVMeJMicron},
		{"VID_152D&PID_0583", "9128", ""},
		{"VID_152D&PID_0583", "", ""},
		{"VID_152D&PID_0581", "", usbSATThenJMicron},
	} {
		if got := usbNVMeBridge(tc.id, func() string { return tc.revision }); got != tc.want {
			t.Errorf("%s rev %s: got %q, want %q", tc.id, tc.revision, got, tc.want)
		}
	}
}

func TestUSBHealthGenericSATFallsBackTo12Byte(t *testing.T) {
	var opcodes []byte
	command := func(cdb []byte, direction byte, data []byte) (scsiReply, error) {
		opcodes = append(opcodes, cdb[0])
		if cdb[0] == 0x85 {
			return scsiReply{status: 2}, nil
		}
		if len(cdb) != 12 || cdb[0] != 0xa1 {
			t.Fatalf("unexpected CDB % X", cdb)
		}
		switch {
		case direction == scsiDataIn && cdb[9] == 0xec:
			binary.LittleEndian.PutUint16(data, 0x0040)
			binary.LittleEndian.PutUint16(data[434:], 1)
		case direction == scsiDataIn && cdb[3] == 0xd0:
			data[0], data[2], data[5], data[511] = 1, 194, 32, 29 // Valid checksum.
		case direction == scsiDataIn && cdb[3] == 0xd1:
			// A zeroed threshold page is sufficient for this fixture.
		case direction == scsiNoData && cdb[3] == 0xda:
			sense := []byte{0x72, 1, 0, 0x1d, 0, 0, 0, 14, 9, 12, 0, 0, 0, 0, 0, 0, 0, 0x4f, 0, 0xc2, 0, 0x50}
			return scsiReply{status: 2, sense: sense}, nil
		default:
			t.Fatalf("unexpected SAT command % X", cdb)
		}
		return scsiReply{}, nil
	}
	report, err := collectUSBHealth(context.Background(), "", command)
	if err != nil || report.State != "未报告阈值告警" || report.Protocol != "ATA" || report.RotationRate != 1 || len(report.Metrics) != 1 {
		t.Fatalf("report=%+v, err=%v", report, err)
	}
	if want := []byte{0x85, 0xa1, 0xa1, 0xa1, 0xa1}; !slices.Equal(opcodes, want) {
		t.Fatalf("opcodes % X, want % X", opcodes, want)
	}
}

func TestUSBHealthASMedia(t *testing.T) {
	command := func(cdb []byte, direction byte, data []byte) (scsiReply, error) {
		if len(cdb) != 16 || cdb[0] != 0xe6 || direction != scsiDataIn {
			t.Fatalf("unexpected ASMedia CDB % X", cdb)
		}
		switch cdb[1] {
		case 2:
			if cdb[3] != 2 || binary.BigEndian.Uint16(cdb[6:]) != 127 || len(data) != 512 {
				t.Fatalf("invalid Get Log Page CDB % X", cdb)
			}
			binary.LittleEndian.PutUint16(data[1:], 305)
			data[3], data[4], data[5] = 100, 10, 1
		case 6:
			if cdb[3] != 1 || len(data) != 4096 {
				t.Fatalf("invalid Identify CDB % X", cdb)
			}
			binary.LittleEndian.PutUint16(data, 0x144d)
			copy(data[64:], "1.23    ")
		default:
			t.Fatalf("unexpected ASMedia opcode %02X", cdb[1])
		}
		return scsiReply{}, nil
	}
	report, err := collectUSBHealth(context.Background(), usbNVMeASMedia, command)
	if err != nil || report.Protocol != "NVMe" || report.Temperature == nil || *report.Temperature != 32 ||
		len(report.Capture) != 512 || report.Details == nil || report.Details.Firmware != "1.23" {
		t.Fatalf("report=%+v, err=%v", report, err)
	}
}

func TestJMicronRequiresSuccessfulNVMeCompletion(t *testing.T) {
	var commands []byte
	command := func(cdb []byte, direction byte, data []byte) (scsiReply, error) {
		if len(cdb) != 12 || cdb[0] != 0xa1 || cdb[4] != 2 || cdb[5] != 0 || len(data) != 512 {
			t.Fatalf("unexpected JMicron CDB % X", cdb)
		}
		commands = append(commands, cdb[1])
		switch cdb[1] {
		case 0x80:
			if direction != scsiDataOut || string(data[:4]) != "NVME" || data[8] != 2 || data[48] != 2 ||
				binary.LittleEndian.Uint32(data[12:]) != 0xffffffff || binary.LittleEndian.Uint16(data[50:]) != 127 {
				t.Fatal("invalid JMicron Get Log Page payload")
			}
		case 0x8f:
			copy(data, "NVME")
			binary.LittleEndian.PutUint32(data[20:], 1<<17)
		}
		return scsiReply{}, nil
	}
	if err := usbNVMeRead(usbNVMeJMicron, command, nvmeGetLog, 2, make([]byte, 512)); err == nil {
		t.Fatal("accepted failed NVMe completion")
	}
	if want := []byte{0x80, 0x82, 0x8f}; !slices.Equal(commands, want) {
		t.Fatalf("commands % X, want % X", commands, want)
	}
}

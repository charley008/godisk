package windows

import (
	"context"
	"encoding/binary"
	"fmt"

	"goDisk/internal/domain"
	"goDisk/internal/protocol"
)

const (
	nvmeGetLog   = 0x02
	nvmeIdentify = 0x06
)

func readUSBNVMe(ctx context.Context, bridge string, command scsiCommand) (domain.Health, error) {
	page := make([]byte, 512)
	if err := usbNVMeRead(bridge, command, nvmeGetLog, 2, page); err != nil {
		return domain.Health{}, fmt.Errorf("读取 USB NVMe SMART/Health: %w", err)
	}
	report, err := protocol.NVMe(page)
	if err != nil || ctx.Err() != nil {
		return report, err
	}
	identify := make([]byte, 4096)
	if err := usbNVMeRead(bridge, command, nvmeIdentify, 1, identify); err == nil {
		if details := protocol.NVMeIdentifyController(identify); details.SMART {
			report.Details = &details
		}
	}
	return report, nil
}

func usbNVMeRead(bridge string, command scsiCommand, opcode, selector byte, data []byte) error {
	var cdb [16]byte
	switch bridge {
	case usbNVMeRealtek:
		cdb[0], cdb[3], cdb[4] = 0xe4, opcode, selector
		binary.LittleEndian.PutUint16(cdb[1:], uint16(len(data)))
	case usbNVMeASMedia:
		cdb[0], cdb[1], cdb[3] = 0xe6, opcode, selector
		if opcode == nvmeGetLog {
			binary.BigEndian.PutUint16(cdb[6:], uint16(len(data)/4-1))
		}
	case usbNVMeJMicron:
		return jmicronNVMeRead(command, opcode, selector, data)
	default:
		return fmt.Errorf("未知 USB NVMe 透传类型 %q", bridge)
	}
	return runSCSI(command, cdb[:], scsiDataIn, data)
}

func jmicronNVMeRead(command scsiCommand, opcode, selector byte, data []byte) error {
	var payload [512]byte
	copy(payload[:4], "NVME")
	payload[8], payload[48] = opcode, selector
	if opcode == nvmeGetLog {
		binary.LittleEndian.PutUint32(payload[12:], 0xffffffff) // Controller-wide log.
		binary.LittleEndian.PutUint16(payload[50:], uint16(len(data)/4-1))
	}
	if err := runSCSI(command, jmicronCDB(0x80, len(payload)), scsiDataOut, payload[:]); err != nil {
		return err
	}
	if err := runSCSI(command, jmicronCDB(0x82, len(data)), scsiDataIn, data); err != nil {
		return err
	}
	var completion [512]byte
	if err := runSCSI(command, jmicronCDB(0x8f, len(completion)), scsiDataIn, completion[:]); err != nil {
		return err
	}
	if string(completion[:4]) != "NVME" {
		return fmt.Errorf("JMicron NVMe 响应签名无效")
	}
	if status := binary.LittleEndian.Uint32(completion[20:]) >> 17; status != 0 {
		return fmt.Errorf("JMicron NVMe 状态 0x%X", status)
	}
	return nil
}

func jmicronCDB(operation byte, size int) []byte {
	return []byte{0xa1, operation, 0, byte(size >> 16), byte(size >> 8), byte(size), 0, 0, 0, 0, 0, 0}
}

func runSCSI(command scsiCommand, cdb []byte, direction byte, data []byte) error {
	reply, err := command(cdb, direction, data)
	if err != nil {
		return err
	}
	return reply.check()
}

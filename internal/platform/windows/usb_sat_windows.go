package windows

import (
	"context"
	"encoding/binary"
	"errors"
	"fmt"

	"goDisk/internal/domain"
)

func readSAT(ctx context.Context, command scsiCommand) (domain.Health, error) {
	var failures error
	for _, size := range []int{16, 12} {
		if err := ctx.Err(); err != nil {
			return domain.Health{}, err
		}
		ata := func(task [7]byte, dataIn bool) ([]byte, uint16, error) {
			return satATA(command, size, task, dataIn)
		}
		identify, _, err := ata([7]byte{0, 1, 0, 0, 0, 0xa0, 0xec}, true)
		if err == nil {
			word := binary.LittleEndian.Uint16(identify)
			if word != 0 && word != 0xffff && word&0x8000 == 0 {
				return collectATA(ctx, identify, ata)
			}
			err = errors.New("ATA Identify 数据无效")
		}
		failures = errors.Join(failures, fmt.Errorf("SAT-%d: %w", size, err))
	}
	return domain.Health{}, failures
}

func satATA(command scsiCommand, cdbSize int, task [7]byte, dataIn bool) ([]byte, uint16, error) {
	// ATA PASS-THROUGH. Request ATA registers for SMART RETURN STATUS.
	protocol, flags, direction := byte(3<<1), byte(0x20), byte(scsiNoData) // Non-data, CK_COND.
	var data []byte
	if dataIn {
		protocol, flags, direction = 4<<1, 0x0e, scsiDataIn // PIO in, block count in sector count.
		data = make([]byte, 512)
	}
	cdb := []byte{0x85, protocol, flags, 0, task[0], 0, task[1], 0, task[2], 0, task[3], 0, task[4], task[5], task[6], 0}
	if cdbSize == 12 {
		cdb = []byte{0xa1, protocol, flags, task[0], task[1], task[2], task[3], task[4], task[5], task[6], 0, 0}
	}
	reply, err := command(cdb, direction, data)
	if err != nil {
		return nil, 0, err
	}
	if dataIn {
		return data, 0, reply.check()
	}
	status, registers, ok := ataReturnDescriptor(reply)
	if !ok {
		return nil, 0, fmt.Errorf("SAT 未返回 ATA 状态寄存器，SCSI 状态 0x%02X，sense %X", reply.status, reply.sense)
	}
	if status&0xa9 != 0 {
		return nil, 0, fmt.Errorf("ATA status 0x%02X", status)
	}
	return nil, registers, nil
}

func ataReturnDescriptor(reply scsiReply) (status byte, registers uint16, ok bool) {
	sense := reply.sense
	if reply.status != 2 || len(sense) < 8 || sense[0]&0x7f != 0x72 || sense[1]&0x0f > 1 {
		return 0, 0, false
	}
	descriptors := sense[8:min(len(sense), 8+int(sense[7]))]
	for len(descriptors) >= 2 {
		size := 2 + int(descriptors[1])
		if size > len(descriptors) {
			break
		}
		if descriptors[0] == 9 && size >= 14 {
			return descriptors[13], uint16(descriptors[11])<<8 | uint16(descriptors[9]), true
		}
		descriptors = descriptors[size:]
	}
	return 0, 0, false
}

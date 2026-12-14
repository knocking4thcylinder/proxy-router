// Command stripmodhash rewrites Swift's __LLVM,__swift_modhash section in a
// macOS static archive so Go 1.27.4+ cgo security checks accept libAtlas.a.
package main

import (
	"bytes"
	"debug/macho"
	"encoding/binary"
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
)

const (
	arMagic    = "!<arch>\n"
	arHeaderSz = 60

	lcSegment64   = 0x19
	machoHeader64 = 32
	segment64Sz   = 72
	section64Sz   = 80
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintf(os.Stderr, "usage: %s <archive.a>\n", os.Args[0])
		os.Exit(2)
	}
	path := os.Args[1]
	data, err := os.ReadFile(path)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := patchArchive(data); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

func patchArchive(data []byte) error {
	if !bytes.HasPrefix(data, []byte(arMagic)) {
		return errors.New("not an ar archive")
	}
	off := len(arMagic)
	for off < len(data) {
		if off+arHeaderSz > len(data) {
			return fmt.Errorf("truncated ar header at offset %d", off)
		}
		hdr := data[off : off+arHeaderSz]
		if hdr[58] != '`' || hdr[59] != '\n' {
			return fmt.Errorf("invalid ar header magic at offset %d", off)
		}
		size, err := strconv.Atoi(strings.TrimSpace(string(hdr[48:58])))
		if err != nil || size < 0 {
			return fmt.Errorf("invalid ar member size at offset %d", off)
		}
		payloadOff := off + arHeaderSz
		if payloadOff+size > len(data) {
			return fmt.Errorf("truncated ar member at offset %d", off)
		}
		objOff := payloadOff
		memberName := strings.TrimRight(string(hdr[:16]), " /")
		if strings.HasPrefix(memberName, "#1/") {
			nameLen, err := strconv.Atoi(strings.TrimSpace(memberName[3:]))
			if err != nil || nameLen < 0 || nameLen > size {
				return fmt.Errorf("invalid BSD ar name length at offset %d", off)
			}
			memberName = cstring(data[payloadOff : payloadOff+nameLen])
			objOff += nameLen
		}
		if !strings.HasPrefix(memberName, "__.SYMDEF") {
			if err := patchMachO(data[objOff : payloadOff+size]); err != nil {
				return err
			}
		}
		off = payloadOff + size
		if size%2 == 1 && off < len(data) {
			off++
		}
	}
	return nil
}

func patchMachO(obj []byte) error {
	if len(obj) < 4 {
		return nil
	}
	var bo binary.ByteOrder
	switch binary.LittleEndian.Uint32(obj[:4]) {
	case macho.Magic64:
		bo = binary.LittleEndian
	case 0xcffaedfe:
		bo = binary.BigEndian
	case macho.MagicFat, 0xbebafeca:
		return errors.New("unexpected universal Mach-O archive member")
	default:
		// Skip symbol table members such as __.SYMDEF SORTED.
		return nil
	}
	if len(obj) < machoHeader64 {
		return errors.New("truncated Mach-O 64-bit header")
	}
	ncmds := int(bo.Uint32(obj[16:20]))
	sizeofcmds := int(bo.Uint32(obj[20:24]))
	if sizeofcmds < 0 || machoHeader64+sizeofcmds > len(obj) {
		return errors.New("invalid Mach-O load commands size")
	}
	cmdOff := machoHeader64
	cmdsEnd := machoHeader64 + sizeofcmds
	for range ncmds {
		if cmdOff+8 > cmdsEnd {
			return errors.New("truncated Mach-O load command")
		}
		cmd := bo.Uint32(obj[cmdOff : cmdOff+4])
		cmdsize := int(bo.Uint32(obj[cmdOff+4 : cmdOff+8]))
		if cmdsize < 8 || cmdOff+cmdsize > cmdsEnd {
			return errors.New("invalid Mach-O load command size")
		}
		if cmd == lcSegment64 {
			if cmdsize < segment64Sz {
				return errors.New("truncated LC_SEGMENT_64 command")
			}
			nsects := int(bo.Uint32(obj[cmdOff+64 : cmdOff+68]))
			if nsects < 0 || segment64Sz+nsects*section64Sz > cmdsize {
				return errors.New("invalid LC_SEGMENT_64 section count")
			}
			for i := range nsects {
				secOff := cmdOff + segment64Sz + i*section64Sz
				sectName := cstring(obj[secOff : secOff+16])
				segName := cstring(obj[secOff+16 : secOff+32])
				if segName != "__LLVM" {
					continue
				}
				if sectName != "__swift_modhash" {
					return fmt.Errorf("unexpected __LLVM section %q", sectName)
				}
				clear(obj[secOff : secOff+32])
				copy(obj[secOff:secOff+16], "__swift_hash")
				copy(obj[secOff+16:secOff+32], "__DATA")
			}
		}
		cmdOff += cmdsize
	}
	return nil
}

func cstring(b []byte) string {
	if i := bytes.IndexByte(b, 0); i >= 0 {
		b = b[:i]
	}
	return string(b)
}

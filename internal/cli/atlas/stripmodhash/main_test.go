package main

import (
	"bytes"
	"debug/macho"
	"encoding/binary"
	"fmt"
	"testing"
)

func buildMachO64Object(sections [][2]string) []byte {
	bo := binary.LittleEndian
	cmdSize := segment64Sz + len(sections)*section64Sz
	payload := make([]byte, len(sections)*16)
	hdr := make([]byte, machoHeader64+cmdSize+len(payload))
	bo.PutUint32(hdr[0:4], macho.Magic64)
	bo.PutUint32(hdr[4:8], uint32(macho.CpuArm64))
	bo.PutUint32(hdr[12:16], uint32(macho.TypeObj))
	bo.PutUint32(hdr[16:20], 1)
	bo.PutUint32(hdr[20:24], uint32(cmdSize))

	cmd := hdr[machoHeader64 : machoHeader64+cmdSize]
	bo.PutUint32(cmd[0:4], lcSegment64)
	bo.PutUint32(cmd[4:8], uint32(cmdSize))
	bo.PutUint64(cmd[40:48], uint64(machoHeader64+cmdSize))
	bo.PutUint64(cmd[48:56], uint64(len(payload)))
	bo.PutUint32(cmd[64:68], uint32(len(sections)))

	for i, s := range sections {
		sec := cmd[segment64Sz+i*section64Sz : segment64Sz+(i+1)*section64Sz]
		copy(sec[0:16], s[1])
		copy(sec[16:32], s[0])
		bo.PutUint64(sec[40:48], 16)
		bo.PutUint32(sec[48:52], uint32(machoHeader64+cmdSize+i*16))
	}
	return hdr
}

func appendArMember(buf *bytes.Buffer, name string, payload []byte) {
	hdr := fmt.Sprintf("%-16s%-12d%-6d%-6d%-8d%-10d`\n", name, 0, 0, 0, 100644, len(payload))
	buf.WriteString(hdr)
	buf.Write(payload)
	if len(payload)%2 == 1 {
		buf.WriteByte('\n')
	}
}

func TestPatchArchive(t *testing.T) {
	symdef := append([]byte("__.SYMDEF SORTED\x00\x00\x00\x00"), make([]byte, 5)...) // odd size to test padding
	obj1 := buildMachO64Object([][2]string{{"__TEXT", "__text"}, {"__LLVM", "__swift_modhash"}})
	longName := "AtlasView.swift.o\x00\x00\x00"
	obj2Payload := append([]byte(longName), buildMachO64Object([][2]string{{"__DATA", "__const"}, {"__LLVM", "__swift_modhash"}})...)

	var ar bytes.Buffer
	ar.WriteString(arMagic)
	appendArMember(&ar, "#1/20", symdef)
	appendArMember(&ar, "Panel.o/", obj1)
	appendArMember(&ar, fmt.Sprintf("#1/%d", len(longName)), obj2Payload)

	data := ar.Bytes()
	origLen := len(data)
	if err := patchArchive(data); err != nil {
		t.Fatal(err)
	}
	if len(data) != origLen {
		t.Fatalf("archive length changed: %d != %d", len(data), origLen)
	}

	// Verify both patched objects parse cleanly via debug/macho and have no __LLVM sections.
	off := len(arMagic) + arHeaderSz + len(symdef) + 1 + arHeaderSz
	for i, objOff := range []int{off, off + len(obj1) + arHeaderSz + len(longName)} {
		end := objOff + len(obj1)
		f, err := macho.NewFile(bytes.NewReader(data[objOff:end]))
		if err != nil {
			t.Fatalf("object %d parse failed: %v", i, err)
		}
		var sawHash bool
		for _, sec := range f.Sections {
			if sec.Seg == "__LLVM" {
				t.Fatalf("object %d retained __LLVM section %s", i, sec.Name)
			}
			if sec.Seg == "__DATA" && sec.Name == "__swift_hash" {
				sawHash = true
			}
		}
		if !sawHash {
			t.Fatalf("object %d missing rewritten __DATA,__swift_hash section", i)
		}
	}
}

func TestPatchArchiveRejectsBitcode(t *testing.T) {
	var ar bytes.Buffer
	ar.WriteString(arMagic)
	appendArMember(&ar, "Bitcode.o/", buildMachO64Object([][2]string{{"__LLVM", "__bitcode"}}))
	if err := patchArchive(ar.Bytes()); err == nil {
		t.Fatal("expected unexpected __LLVM section error")
	}
}

func TestPatchArchiveRejectsNonArchive(t *testing.T) {
	if err := patchArchive([]byte("not-an-archive")); err == nil {
		t.Fatal("expected archive error")
	}
}

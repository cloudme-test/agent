// Package elfdyn gives a static Go executable an empty dynamic segment, so that
// the ujail of older OpenWrt releases can start it.
//
// procd's ujail looks at the program it starts to find the shared libraries the
// jail must contain. Up to procd 2022-06-01 (OpenWrt 21.02 and 22.03) it refuses
// a program without a PT_DYNAMIC program header ("jail: failed to load the
// .dynamic section from ..." and "jail: failed to load dependencies"), and procd
// then restarts the service forever. Newer procd (from 2022-10-09, OpenWrt 23.05
// and later) accepts such a program. A Go program built with CGO_ENABLED=0 has
// no PT_DYNAMIC, and Go can not link it as a static PIE either: -buildmode=pie
// needs the system's dynamic loader to relocate it (and external linking on most
// architectures).
//
// AddEmptyDynamic adds one program header to the executable: a PT_DYNAMIC whose
// dynamic array has a DT_STRTAB pointing at an empty string table, DT_STRSZ 1 and
// DT_NULL, and nothing else: no DT_NEEDED, no interpreter. The header, the array
// and the string table go right after the program header table, in the first page
// of the file, which the first PT_LOAD already maps; the section header table that
// the Go linker puts there moves up into the zero padding before the build-id
// notes. The file keeps its size and stays an ET_EXEC without PT_INTERP: the kernel loads it exactly as before (it does not read
// PT_DYNAMIC of an executable without an interpreter), and every ujail finds a
// dynamic section that names no library. The change is a pure function of the
// input, so a rebuild still matches byte for byte.
package elfdyn

import (
	"bytes"
	"debug/elf"
	"encoding/binary"
	"errors"
	"fmt"
)

// layout holds the fields of an ELF file that this package reads and writes.
type layout struct {
	is64      bool
	bo        binary.ByteOrder
	typ       elf.Type
	phoff     uint64
	phentsize uint64
	phnum     uint64
	shoff     uint64
	shentsize uint64
	shnum     uint64
	progs     []prog
}

type prog struct {
	typ                  elf.ProgType
	flags                elf.ProgFlag
	off, vaddr, paddr    uint64
	filesz, memsz, align uint64
}

func (l *layout) word() uint64 {
	if l.is64 {
		return 8
	}
	return 4
}

// parse reads the ELF header and the program headers of b.
func parse(b []byte) (*layout, error) {
	if len(b) < 52 || !bytes.Equal(b[:4], []byte(elf.ELFMAG)) {
		return nil, errors.New("elfdyn: not an ELF file")
	}
	l := &layout{}
	switch elf.Class(b[elf.EI_CLASS]) {
	case elf.ELFCLASS32:
	case elf.ELFCLASS64:
		l.is64 = true
	default:
		return nil, fmt.Errorf("elfdyn: unknown ELF class %d", b[elf.EI_CLASS])
	}
	switch elf.Data(b[elf.EI_DATA]) {
	case elf.ELFDATA2LSB:
		l.bo = binary.LittleEndian
	case elf.ELFDATA2MSB:
		l.bo = binary.BigEndian
	default:
		return nil, fmt.Errorf("elfdyn: unknown ELF byte order %d", b[elf.EI_DATA])
	}
	l.typ = elf.Type(l.bo.Uint16(b[16:]))
	wantEh, wantPh := uint64(52), uint64(32)
	if l.is64 {
		if len(b) < 64 {
			return nil, errors.New("elfdyn: short ELF header")
		}
		l.phoff = l.bo.Uint64(b[32:])
		l.shoff = l.bo.Uint64(b[40:])
		l.phentsize = uint64(l.bo.Uint16(b[54:]))
		l.phnum = uint64(l.bo.Uint16(b[56:]))
		l.shentsize = uint64(l.bo.Uint16(b[58:]))
		l.shnum = uint64(l.bo.Uint16(b[60:]))
		wantEh, wantPh = 64, 56
	} else {
		l.phoff = uint64(l.bo.Uint32(b[28:]))
		l.shoff = uint64(l.bo.Uint32(b[32:]))
		l.phentsize = uint64(l.bo.Uint16(b[42:]))
		l.phnum = uint64(l.bo.Uint16(b[44:]))
		l.shentsize = uint64(l.bo.Uint16(b[46:]))
		l.shnum = uint64(l.bo.Uint16(b[48:]))
	}
	if l.phentsize != wantPh {
		return nil, fmt.Errorf("elfdyn: program header size %d, want %d", l.phentsize, wantPh)
	}
	if l.phoff < wantEh || l.phnum == 0 || l.phnum >= 0xffff || l.phoff > uint64(len(b)) || l.phnum*l.phentsize > uint64(len(b))-l.phoff {
		return nil, errors.New("elfdyn: program headers out of bounds")
	}
	for i := uint64(0); i < l.phnum; i++ {
		p := b[l.phoff+i*l.phentsize:]
		var ph prog
		if l.is64 {
			ph = prog{typ: elf.ProgType(l.bo.Uint32(p[0:])), flags: elf.ProgFlag(l.bo.Uint32(p[4:])),
				off: l.bo.Uint64(p[8:]), vaddr: l.bo.Uint64(p[16:]), paddr: l.bo.Uint64(p[24:]),
				filesz: l.bo.Uint64(p[32:]), memsz: l.bo.Uint64(p[40:]), align: l.bo.Uint64(p[48:])}
		} else {
			ph = prog{typ: elf.ProgType(l.bo.Uint32(p[0:])), off: uint64(l.bo.Uint32(p[4:])),
				vaddr: uint64(l.bo.Uint32(p[8:])), paddr: uint64(l.bo.Uint32(p[12:])),
				filesz: uint64(l.bo.Uint32(p[16:])), memsz: uint64(l.bo.Uint32(p[20:])),
				flags: elf.ProgFlag(l.bo.Uint32(p[24:])), align: uint64(l.bo.Uint32(p[28:]))}
		}
		if ph.filesz > 0 && (ph.off > uint64(len(b)) || ph.filesz > uint64(len(b))-ph.off) {
			return nil, fmt.Errorf("elfdyn: segment %v out of bounds", ph.typ)
		}
		l.progs = append(l.progs, ph)
	}
	return l, nil
}

// putProg writes ph as program header number i of b.
func (l *layout) putProg(b []byte, i uint64, ph prog) {
	p := b[l.phoff+i*l.phentsize:]
	if l.is64 {
		l.bo.PutUint32(p[0:], uint32(ph.typ))
		l.bo.PutUint32(p[4:], uint32(ph.flags))
		l.bo.PutUint64(p[8:], ph.off)
		l.bo.PutUint64(p[16:], ph.vaddr)
		l.bo.PutUint64(p[24:], ph.paddr)
		l.bo.PutUint64(p[32:], ph.filesz)
		l.bo.PutUint64(p[40:], ph.memsz)
		l.bo.PutUint64(p[48:], ph.align)
		return
	}
	l.bo.PutUint32(p[0:], uint32(ph.typ))
	l.bo.PutUint32(p[4:], uint32(ph.off))
	l.bo.PutUint32(p[8:], uint32(ph.vaddr))
	l.bo.PutUint32(p[12:], uint32(ph.paddr))
	l.bo.PutUint32(p[16:], uint32(ph.filesz))
	l.bo.PutUint32(p[20:], uint32(ph.memsz))
	l.bo.PutUint32(p[24:], uint32(ph.flags))
	l.bo.PutUint32(p[28:], uint32(ph.align))
}

// firstLoad returns the first PT_LOAD in table order: the one ujail uses to turn
// addresses into file offsets.
func (l *layout) firstLoad() (prog, bool) {
	for _, ph := range l.progs {
		if ph.typ == elf.PT_LOAD {
			return ph, true
		}
	}
	return prog{}, false
}

// sections returns the file range of the section header table ([0, 0) when there is
// none) and the file ranges of the sections that have contents in the file.
func (l *layout) sections(b []byte) (tbl [2]uint64, contents [][2]uint64, err error) {
	if l.shoff == 0 || l.shnum == 0 {
		return tbl, nil, nil
	}
	want := uint64(40)
	if l.is64 {
		want = 64
	}
	if l.shentsize != want || l.shnum >= 0xff00 || l.shoff > uint64(len(b)) || l.shnum*l.shentsize > uint64(len(b))-l.shoff {
		return tbl, nil, errors.New("elfdyn: section headers out of bounds")
	}
	tbl = [2]uint64{l.shoff, l.shoff + l.shnum*l.shentsize}
	for i := uint64(0); i < l.shnum; i++ {
		s := b[l.shoff+i*l.shentsize:]
		typ := elf.SectionType(l.bo.Uint32(s[4:]))
		var off, size uint64
		if l.is64 {
			off, size = l.bo.Uint64(s[24:]), l.bo.Uint64(s[32:])
		} else {
			off, size = uint64(l.bo.Uint32(s[16:])), uint64(l.bo.Uint32(s[20:]))
		}
		if typ == elf.SHT_NULL || typ == elf.SHT_NOBITS || size == 0 {
			continue
		}
		if off > uint64(len(b)) || size > uint64(len(b))-off {
			return tbl, nil, errors.New("elfdyn: a section is out of bounds")
		}
		contents = append(contents, [2]uint64{off, off + size})
	}
	return tbl, contents, nil
}

func overlaps(a, b [2]uint64) bool { return a[0] < b[1] && b[0] < a[1] }

// dynEntries is the dynamic array AddEmptyDynamic writes: DT_STRTAB, DT_STRSZ and
// DT_NULL.
const dynEntries = 3

// AddEmptyDynamic returns a copy of the static executable b with an empty
// dynamic segment (see the package documentation). The new program header must
// follow the table: where the Go linker put the section header table right after
// it (Go 1.27 does), that table moves up by as much as the new program header, the
// dynamic array and the string table need, into the zero padding that follows it
// (the section headers are not used to run the program, and e_shoff follows them).
// It refuses anything that is not an ET_EXEC without PT_INTERP and PT_DYNAMIC whose
// program header table is described by a PT_PHDR and sits at the start of the first
// PT_LOAD, and it writes only into bytes it has checked to be zero padding that no
// segment and no section covers (besides the first PT_LOAD and PT_PHDR, which map
// the whole header page).
func AddEmptyDynamic(b []byte) ([]byte, error) {
	l, err := parse(b)
	if err != nil {
		return nil, err
	}
	if l.typ != elf.ET_EXEC {
		return nil, fmt.Errorf("elfdyn: ELF type %v, want ET_EXEC", l.typ)
	}
	for _, ph := range l.progs {
		switch ph.typ {
		case elf.PT_INTERP:
			return nil, errors.New("elfdyn: the program has an interpreter (it is not static)")
		case elf.PT_DYNAMIC:
			return nil, errors.New("elfdyn: the program has a PT_DYNAMIC already")
		}
	}
	tableEnd := l.phoff + l.phnum*l.phentsize
	phdr := l.progs[0]
	if phdr.typ != elf.PT_PHDR || phdr.off != l.phoff || phdr.filesz != l.phnum*l.phentsize || phdr.memsz != phdr.filesz {
		return nil, errors.New("elfdyn: the first program header is not a PT_PHDR describing the table")
	}
	load, ok := l.firstLoad()
	if !ok || load.off != 0 {
		return nil, errors.New("elfdyn: the first PT_LOAD does not map the start of the file")
	}
	shTable, contents, err := l.sections(b)
	if err != nil {
		return nil, err
	}
	w := l.word()
	align := func(n uint64) uint64 { return (n + w - 1) &^ (w - 1) }
	dynOff := align(tableEnd + l.phentsize)
	dynSize := dynEntries * 2 * w
	strOff := dynOff + dynSize
	ours := [2]uint64{tableEnd, strOff + 1} // the new program header, the dynamic array, the string table (one NUL)
	// Where the section header table is in the way, it moves to just after ours.
	newShoff := l.shoff
	if shTable[1] > shTable[0] && overlaps(shTable, ours) {
		if shTable[0] < tableEnd {
			return nil, errors.New("elfdyn: the section header table overlaps the program header table")
		}
		newShoff = align(ours[1])
	}
	newShTable := [2]uint64{newShoff, newShoff + (shTable[1] - shTable[0])}
	// span is every byte that changes: ours, and when the section header table moves, up to
	// its new end. Besides the table that moves, it must be zero padding now, and no segment
	// or section may cover any of it.
	span, claimed := ours, [][2]uint64{ours}
	if newShoff != l.shoff {
		span = [2]uint64{ours[0], newShTable[1]}
		claimed = [][2]uint64{{ours[0], shTable[0]}, {shTable[1], newShTable[1]}}
	}
	if span[1] > load.filesz || span[1] > uint64(len(b)) {
		return nil, errors.New("elfdyn: no room for the dynamic segment in the first PT_LOAD")
	}
	for _, r := range claimed {
		for i := r[0]; i < r[1]; i++ {
			if b[i] != 0 {
				return nil, fmt.Errorf("elfdyn: byte at offset %#x is not zero padding", i)
			}
		}
	}
	for _, ph := range l.progs {
		if ph == phdr || ph == load || ph.filesz == 0 {
			continue
		}
		if overlaps([2]uint64{ph.off, ph.off + ph.filesz}, span) {
			return nil, fmt.Errorf("elfdyn: segment %v at %#x is in the way", ph.typ, ph.off)
		}
	}
	for _, c := range contents {
		if overlaps(c, span) {
			return nil, fmt.Errorf("elfdyn: the section at %#x is in the way", c[0])
		}
	}

	out := bytes.Clone(b)
	if newShoff != l.shoff {
		tbl := bytes.Clone(b[shTable[0]:shTable[1]])
		clear(out[shTable[0]:shTable[1]])
		copy(out[newShTable[0]:], tbl)
		if l.is64 {
			l.bo.PutUint64(out[40:], newShoff)
		} else {
			l.bo.PutUint32(out[32:], uint32(newShoff))
		}
	}
	// The table grows by one entry: e_phnum and the PT_PHDR that describes it.
	if l.is64 {
		l.bo.PutUint16(out[56:], uint16(l.phnum+1))
	} else {
		l.bo.PutUint16(out[44:], uint16(l.phnum+1))
	}
	phdr.filesz += l.phentsize
	phdr.memsz += l.phentsize
	l.putProg(out, 0, phdr)
	l.putProg(out, l.phnum, prog{typ: elf.PT_DYNAMIC, flags: elf.PF_R, off: dynOff,
		vaddr: load.vaddr + dynOff, paddr: load.paddr + dynOff, filesz: dynSize, memsz: dynSize, align: w})
	entries := [dynEntries][2]uint64{
		{uint64(elf.DT_STRTAB), load.vaddr + strOff},
		{uint64(elf.DT_STRSZ), 1},
		{uint64(elf.DT_NULL), 0},
	}
	for i, e := range entries {
		at := dynOff + uint64(i)*2*w
		if l.is64 {
			l.bo.PutUint64(out[at:], e[0])
			l.bo.PutUint64(out[at+w:], e[1])
		} else {
			l.bo.PutUint32(out[at:], uint32(e[0]))
			l.bo.PutUint32(out[at+w:], uint32(e[1]))
		}
	}
	if err := Check(out); err != nil {
		return nil, fmt.Errorf("elfdyn: the result does not pass its own check: %w", err)
	}
	return out, nil
}

// Check returns nil when b is an executable that every ujail can start without
// adding a library to its jail: an ET_EXEC without PT_INTERP with exactly one
// PT_DYNAMIC, inside the file, whose entries (all of them, as ujail reads them:
// up to the end of the segment, not only up to DT_NULL) name no library (no
// DT_NEEDED) and no library path (no DT_RPATH, DT_RUNPATH), with a DT_NULL, and
// whose first DT_STRTAB lies inside the file as the first PT_LOAD maps it.
func Check(b []byte) error {
	l, err := parse(b)
	if err != nil {
		return err
	}
	if l.typ != elf.ET_EXEC {
		return fmt.Errorf("elfdyn: ELF type %v, want ET_EXEC", l.typ)
	}
	var dyn []prog
	for _, ph := range l.progs {
		switch ph.typ {
		case elf.PT_INTERP:
			return errors.New("elfdyn: the program has an interpreter")
		case elf.PT_DYNAMIC:
			dyn = append(dyn, ph)
		}
	}
	if len(dyn) != 1 {
		return fmt.Errorf("elfdyn: %d PT_DYNAMIC program headers, want 1", len(dyn))
	}
	load, ok := l.firstLoad()
	if !ok || load.off > load.vaddr {
		return errors.New("elfdyn: no usable first PT_LOAD")
	}
	delta := load.vaddr - load.off
	d := dyn[0]
	w := l.word()
	if d.filesz == 0 || d.filesz%(2*w) != 0 {
		return errors.New("elfdyn: PT_DYNAMIC is not a whole number of entries")
	}
	strtab, null := false, false
	for at := d.off; at < d.off+d.filesz; at += 2 * w {
		var tag, val uint64
		if l.is64 {
			tag, val = l.bo.Uint64(b[at:]), l.bo.Uint64(b[at+w:])
		} else {
			tag, val = uint64(l.bo.Uint32(b[at:])), uint64(l.bo.Uint32(b[at+w:]))
		}
		switch elf.DynTag(tag) {
		case elf.DT_NULL:
			null = true
		case elf.DT_NEEDED, elf.DT_RPATH, elf.DT_RUNPATH:
			return fmt.Errorf("elfdyn: the dynamic array has %v", elf.DynTag(tag))
		case elf.DT_STRTAB:
			// ujail takes the first one and reads it at the address minus the first
			// PT_LOAD's address-to-offset difference.
			if !strtab && (val < delta || val-delta >= uint64(len(b))) {
				return errors.New("elfdyn: DT_STRTAB outside the file")
			}
			strtab = true
		}
	}
	if !null {
		return errors.New("elfdyn: the dynamic array has no DT_NULL")
	}
	if !strtab {
		return errors.New("elfdyn: the dynamic array has no DT_STRTAB")
	}
	return nil
}

package newgrf

import (
	"archive/tar"
	"bytes"
	"crypto/md5"
	"encoding/binary"
	"errors"
	"fmt"
	"strings"
	"testing"
)

// action8 builds the content of an Action 8 pseudo sprite.
func action8(version byte, grfid, name, description string) []byte {
	b := append([]byte{actionInfo, version}, grfid...)
	b = append(append(b, name...), 0)
	return append(append(b, description...), 0)
}

// buildV1 builds a container version 1 GRF from pseudo sprites.
func buildV1(sprites ...[]byte) []byte {
	var b bytes.Buffer
	add := func(content []byte) {
		b.Write(binary.LittleEndian.AppendUint16(nil, uint16(len(content))))
		b.WriteByte(pseudoSprite)
		b.Write(content)
	}
	add(binary.LittleEndian.AppendUint32(nil, uint32(len(sprites))))
	for _, s := range sprites {
		add(s)
	}
	b.Write([]byte{0, 0})       // end of sprites
	b.Write([]byte{0, 0, 0, 0}) // checksum
	return b.Bytes()
}

// buildV2 builds a container version 2 GRF from pseudo sprites, followed by the
// given sprite section.
func buildV2(spriteSection []byte, sprites ...[]byte) []byte {
	var data bytes.Buffer
	data.WriteByte(0) // compression
	add := func(content []byte) {
		data.Write(binary.LittleEndian.AppendUint32(nil, uint32(len(content))))
		data.WriteByte(pseudoSprite)
		data.Write(content)
	}
	add(binary.LittleEndian.AppendUint32(nil, uint32(len(sprites))))
	for _, s := range sprites {
		add(s)
	}
	data.Write([]byte{0, 0, 0, 0}) // end of sprites

	out := binary.LittleEndian.AppendUint32([]byte(containerMagic), uint32(data.Len()))
	return append(append(out, data.Bytes()...), spriteSection...)
}

// spriteSection is a sprite section with one tiny sprite.
func spriteSection() []byte {
	b := binary.LittleEndian.AppendUint32(nil, 1) // id
	b = binary.LittleEndian.AppendUint32(b, 11)   // length
	b = append(b, 0x04, 0x00, 1, 0, 1, 0, 0, 0, 0, 1, 0)
	return append(b, 0, 0, 0, 0)
}

func md5Of(b []byte) string { return fmt.Sprintf("%X", md5.Sum(b)) }

type member struct {
	name     string
	data     []byte
	typeflag byte
	format   tar.Format
}

func buildTar(t *testing.T, members ...member) []byte {
	t.Helper()
	var b bytes.Buffer
	w := tar.NewWriter(&b)
	for _, m := range members {
		h := &tar.Header{Name: m.name, Mode: 0o644, Size: int64(len(m.data)), Typeflag: m.typeflag, Format: m.format}
		if h.Typeflag == 0 {
			h.Typeflag = tar.TypeReg
		}
		if h.Typeflag == tar.TypeSymlink {
			h.Linkname = "elsewhere"
		}
		if err := w.WriteHeader(h); err != nil {
			t.Fatalf("write header %q: %v", m.name, err)
		}
		if _, err := w.Write(m.data); err != nil {
			t.Fatalf("write %q: %v", m.name, err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func parseTar(data []byte) ([]ArchiveEntry, error) {
	return ParseArchive(bytes.NewReader(data), int64(len(data)))
}

func TestParseContainerV1(t *testing.T) {
	data := buildV1(action8(8, "AB\x01\x02", "Test Set", "A description"))
	got, err := Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	want := Info{GRFID: "41420102", MD5: md5Of(data), Name: "Test Set", Description: "A description", Version: 8, ContainerVersion: 1}
	if got != want {
		t.Errorf("Parse = %+v, want %+v", got, want)
	}
}

func TestParseContainerV2HashesDataSectionOnly(t *testing.T) {
	data := buildV2(spriteSection(), action8(8, "AB\x01\x02", "Test Set", ""))
	got, err := Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	hashed := data[:len(data)-len(spriteSection())]
	want := Info{GRFID: "41420102", MD5: md5Of(hashed), Name: "Test Set", Version: 8, ContainerVersion: 2}
	if got != want {
		t.Errorf("Parse = %+v, want %+v", got, want)
	}
	if got.MD5 == md5Of(data) {
		t.Error("checksum covers the sprite section")
	}
}

func TestParseSkipsEarlierPseudoSprites(t *testing.T) {
	data := buildV2(nil, []byte("\x14CINFO\x00"), []byte{0x07, 1, 2}, action8(7, "XY12", "N", "D"),
		action8(7, "ZZZZ", "second", ""))
	got, err := Parse(data)
	if err != nil {
		t.Fatal(err)
	}
	if got.GRFID != "58593132" || got.Name != "N" || got.Version != 7 {
		t.Errorf("Parse = %+v", got)
	}
}

func TestParseWithoutTerminators(t *testing.T) {
	got, err := Parse(buildV1([]byte("\x08\x08ABCDname")))
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "name" || got.Description != "" {
		t.Errorf("Parse = %+v", got)
	}
}

func TestParseRejects(t *testing.T) {
	valid := buildV2(nil, action8(8, "ABCD", "n", "d"))
	compressed := bytes.Clone(valid)
	compressed[containerHeaderLen] = 1
	realSpriteFirst := buildV1(action8(8, "ABCD", "n", "d"))
	// Turn Action 8 into a real sprite: its type byte follows the 7 byte first
	// sprite and the 2 byte size.
	realSpriteFirst[9] = 0x01

	tests := map[string][]byte{
		"empty":             nil,
		"text":              []byte("hello, world, this is not a grf"),
		"unknown container": {0, 0, 'N', 'O', 'P', 'E', 0, 0, 0, 0, 0, 0, 0, 0, 0},
		"magic only":        []byte(containerMagic),
		"truncated v1":      buildV1(action8(8, "ABCD", "name", ""))[:14],
		"truncated v2":      valid[:len(valid)-8],
		"compressed":        compressed,
		"no action 8":       buildV1([]byte{0x07, 1}),
		"graphics first":    realSpriteFirst,
		"short action 8":    buildV1([]byte{0x08, 0x08, 'A', 'B'}),
		"version too old":   buildV1(action8(1, "ABCD", "n", "")),
		"version too new":   buildV1(action8(9, "ABCD", "n", "")),
		"zero grfid":        buildV1(action8(8, "\x00\x00\x00\x00", "n", "")),
		"system grfid":      buildV1(action8(8, "\xffBCD", "n", "")),
	}
	for name, data := range tests {
		t.Run(name, func(t *testing.T) {
			if got, err := Parse(data); !errors.Is(err, ErrInvalidFile) {
				t.Errorf("Parse = %+v, %v; want ErrInvalidFile", got, err)
			}
		})
	}
}

func TestDecodeText(t *testing.T) {
	tests := []struct {
		name      string
		in        string
		multiline bool
		want      string
	}{
		{"ascii", "OpenGFX 8.0", false, "OpenGFX 8.0"},
		{"latin1", "Z\xfcge \xa9 2020", false, "Züge © 2020"},
		{"utf8", "\u00deZüge — Ж {x}", false, "Züge — Ж {x}"},
		{"colour codes", "\x98Licence: \x89GPL\x0e!", false, "Licence: GPL!"},
		{"utf8 control codes", "\u00de\ue098Red\ue09a\x03\x01\x02 text", false, "Red text"},
		{"private use", "\u00dea\ue200b", false, "ab"},
		{"newline kept", "one \x0d two", true, "one\ntwo"},
		{"newline replaced", "one\x0dtwo", false, "one two"},
		{"arguments skipped", "a\x81XYb\x9a\x03XYc\x01Zd", false, "abc d"},
		{"extended end", "a\x9a\x00bc", false, "a"},
		{"truncated argument", "a\x81X", false, "a"},
		{"glyphs", "5\x9e \xafx\xb4", false, "5€ →x"},
		{"invalid utf8 byte", "\u00deZ\xfcg", false, "Züg"},
		{"empty", "", false, ""},
	}
	for _, tc := range tests {
		if got := decodeText([]byte(tc.in), tc.multiline); got != tc.want {
			t.Errorf("%s: decodeText(%q) = %q, want %q", tc.name, tc.in, got, tc.want)
		}
	}
}

func TestParseArchive(t *testing.T) {
	one := buildV1(action8(8, "AAA1", "One", ""))
	two := buildV2(spriteSection(), action8(8, "BBB2", "Two", ""))
	longDir := strings.Repeat("d", 120) // splits into the ustar prefix field
	entries, err := parseTar(buildTar(t,
		member{name: "Pack-1.0/", typeflag: tar.TypeDir},
		member{name: "Pack-1.0/readme.txt", data: []byte("hi")},
		member{name: "Pack-1.0/link.grf", typeflag: tar.TypeSymlink},
		member{name: "Pack-1.0/One.GRF", data: one},
		member{name: "Pack-1.0/broken.grf", data: []byte("nonsense")},
		member{name: "pack-1.0/one.grf", data: two}, // same name to OpenTTD
		member{name: longDir + "/two.grf", data: two, format: tar.FormatUSTAR},
		member{name: "pax.grf", data: one, format: tar.FormatPAX},
	))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range entries {
		got = append(got, e.Path+" "+e.Info.Name)
	}
	want := []string{"Pack-1.0/One.GRF One", longDir + "/two.grf Two", "pax.grf One"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("entries = %q, want %q", got, want)
	}
	if entries[0].SizeBytes != int64(len(one)) || entries[0].Info.MD5 != md5Of(one) {
		t.Errorf("first entry = %+v", entries[0])
	}
}

func TestParseArchiveRejects(t *testing.T) {
	grf := buildV1(action8(8, "AAA1", "One", ""))
	good := member{name: "ok.grf", data: grf}
	long := strings.Repeat("n", 150) + ".grf"
	tests := map[string][]byte{
		"garbage":       bytes.Repeat([]byte("x"), 2048),
		"empty":         buildTar(t),
		"no grf":        buildTar(t, member{name: "readme.txt", data: []byte("hi")}),
		"only broken":   buildTar(t, member{name: "a.grf", data: []byte("nonsense")}),
		"parent":        buildTar(t, good, member{name: "../evil.grf", data: grf}),
		"nested parent": buildTar(t, good, member{name: "a/../../evil.txt", data: grf}),
		"backslash":     buildTar(t, good, member{name: `a\..\evil.grf`, data: grf}),
		"absolute":      buildTar(t, good, member{name: "/etc/evil.grf", data: grf}),
		"drive":         buildTar(t, good, member{name: "C:/evil.grf", data: grf}),
		"dot prefix":    buildTar(t, member{name: "./a.grf", data: grf}),
		"quote":         buildTar(t, member{name: `a"b.grf`, data: grf}),
		"equals":        buildTar(t, member{name: "a=b.grf", data: grf}),
		"gnu long name": buildTar(t, member{name: long, data: grf, format: tar.FormatGNU}),
		"pax long name": buildTar(t, member{name: long, data: grf, format: tar.FormatPAX}),
		"truncated":     buildTar(t, good)[:520],
	}
	for name, data := range tests {
		t.Run(name, func(t *testing.T) {
			if got, err := parseTar(data); !errors.Is(err, ErrInvalidFile) {
				t.Errorf("ParseArchive = %+v, %v; want ErrInvalidFile", got, err)
			}
		})
	}
}

func TestParseArchiveRejectsUnreadableSize(t *testing.T) {
	data := buildTar(t, member{name: "a.grf", data: buildV1(action8(8, "AAA1", "One", ""))})
	// A leading blank is fine, but OpenTTD and Go must agree on the number.
	data[124] = ' '
	// Fix up the header checksum.
	copy(data[148:156], "        ")
	sum := 0
	for _, c := range data[:512] {
		sum += int(c)
	}
	copy(data[148:156], fmt.Sprintf("%06o\x00 ", sum))
	if _, err := parseTar(data); err != nil {
		t.Errorf("ParseArchive with padded size: %v", err)
	}
}

func TestParseArchiveTooManyMembers(t *testing.T) {
	members := make([]member, maxArchiveEntries+1)
	for i := range members {
		members[i] = member{name: fmt.Sprintf("f%d", i)}
	}
	if _, err := parseTar(buildTar(t, members...)); !errors.Is(err, ErrTooLarge) {
		t.Errorf("ParseArchive = %v, want ErrTooLarge", err)
	}
}

func FuzzParse(f *testing.F) {
	f.Add(buildV1(action8(8, "ABCD", "n", "d")))
	f.Add(buildV2(spriteSection(), action8(8, "ABCD", "\u00den\ue09a", "d")))
	f.Fuzz(func(t *testing.T, data []byte) {
		info, err := Parse(data)
		if err == nil && (len(info.GRFID) != 8 || len(info.MD5) != 32) {
			t.Errorf("Parse = %+v", info)
		}
	})
}

func FuzzParseArchive(f *testing.F) {
	var seed bytes.Buffer
	w := tar.NewWriter(&seed)
	grf := buildV1(action8(8, "ABCD", "n", "d"))
	if err := w.WriteHeader(&tar.Header{Name: "a.grf", Mode: 0o644, Size: int64(len(grf))}); err != nil {
		f.Fatal(err)
	}
	if _, err := w.Write(grf); err != nil {
		f.Fatal(err)
	}
	if err := w.Close(); err != nil {
		f.Fatal(err)
	}
	f.Add(seed.Bytes())
	f.Fuzz(func(t *testing.T, data []byte) {
		entries, err := parseTar(data)
		if err == nil && len(entries) == 0 {
			t.Error("accepted an archive without NewGRFs")
		}
	})
}

package bananas

import (
	"bytes"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"io"
	"net/url"
	"strings"
	"unicode"
)

// A packet is its total size (uint16, little endian, itself included), a type
// byte and the payload. See src/network/core/tcp_content_type.h and
// src/network/network_content.cpp of OpenTTD 15.3.
const (
	sizeFieldLen  = 2
	headerLen     = sizeFieldLen + 1
	maxPacketSize = 32767 // TCP_MTU
	md5Len        = 16
)

type packetType uint8

const (
	packetClientInfoList packetType = 0
	packetClientInfoID   packetType = 1
	packetServerInfo     packetType = 4
)

const (
	// anyVersion in place of the packed OpenTTD version announces that a list
	// of branch versions follows.
	anyVersion     uint32 = 0xFFFFFFFF
	branchName            = "vanilla"
	openTTDVersion        = "15.3" // content incompatible with it is not listed

	invalidContentID uint32 = 0xFFFFFFFF
)

func newPacket(t packetType) []byte { return []byte{0, 0, byte(t)} }

// finishPacket fills in the size of a packet started with newPacket.
func finishPacket(p []byte) []byte {
	binary.LittleEndian.PutUint16(p, uint16(len(p)))
	return p
}

// encodeInfoList asks for all content of a type that OpenTTD 15.3 can use.
func encodeInfoList(t ContentType) []byte {
	p := append(newPacket(packetClientInfoList), byte(t))
	p = binary.LittleEndian.AppendUint32(p, anyVersion)
	p = append(p, 1) // number of branches
	p = append(append(p, branchName...), 0)
	p = append(append(p, openTTDVersion...), 0)
	return finishPacket(p)
}

// encodeInfoID asks about content by ID. The caller keeps ids short enough for
// one packet.
func encodeInfoID(ids ...uint32) []byte {
	p := binary.LittleEndian.AppendUint16(newPacket(packetClientInfoID), uint16(len(ids)))
	for _, id := range ids {
		p = binary.LittleEndian.AppendUint32(p, id)
	}
	return finishPacket(p)
}

// readPacket reads one packet. A clean end of stream between packets is io.EOF.
func readPacket(r io.Reader) (packetType, []byte, error) {
	var header [sizeFieldLen]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return 0, nil, fmt.Errorf("read packet size: %w", err)
	}
	size := int(binary.LittleEndian.Uint16(header[:]))
	if size < headerLen || size > maxPacketSize {
		return 0, nil, fmt.Errorf("%w: invalid packet size %d", ErrUpstream, size)
	}
	body := make([]byte, size-sizeFieldLen)
	if _, err := io.ReadFull(r, body); err != nil {
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		return 0, nil, fmt.Errorf("read packet body: %w", err)
	}
	return packetType(body[0]), body[1:], nil
}

// packetReader decodes a payload. Reading past the end records an error and
// yields zero values; check err once after decoding.
type packetReader struct {
	data []byte
	err  error
}

func (r *packetReader) take(n int) []byte {
	if r.err != nil {
		return nil
	}
	if len(r.data) < n {
		r.err = fmt.Errorf("%w: truncated packet: need %d bytes, have %d", ErrUpstream, n, len(r.data))
		return nil
	}
	v := r.data[:n]
	r.data = r.data[n:]
	return v
}

func (r *packetReader) uint8() uint8 {
	if v := r.take(1); v != nil {
		return v[0]
	}
	return 0
}

func (r *packetReader) uint32() uint32 {
	if v := r.take(4); v != nil {
		return binary.LittleEndian.Uint32(v)
	}
	return 0
}

func (r *packetReader) string() string {
	if r.err != nil {
		return ""
	}
	end := bytes.IndexByte(r.data, 0)
	if end < 0 {
		r.err = fmt.Errorf("%w: unterminated string", ErrUpstream)
		return ""
	}
	v := string(r.data[:end])
	r.data = r.data[end+1:]
	return strings.ToValidUTF8(v, "�")
}

// decodeInfo decodes the payload of a SERVER_INFO packet. Trailing bytes are
// ignored.
func decodeInfo(payload []byte) (Entry, error) {
	r := &packetReader{data: payload}
	t := ContentType(r.uint8())
	e := Entry{
		ContentID:   r.uint32(),
		FileSize:    r.uint32(),
		Name:        cleanText(r.string(), false),
		Version:     cleanText(r.string(), false),
		URL:         webURL(r.string()),
		Description: cleanText(r.string(), true),
	}
	// OpenTTD reads the unique ID as a little endian number and prints a GRF ID
	// as that number in hex.
	e.UniqueID = fmt.Sprintf("%08X", r.uint32())
	e.MD5 = strings.ToUpper(hex.EncodeToString(r.take(md5Len)))

	deps := int(r.uint8())
	e.Dependencies = make([]uint32, 0, deps)
	for range deps {
		e.Dependencies = append(e.Dependencies, r.uint32())
	}
	tags := int(r.uint8())
	e.Tags = make([]string, 0, tags)
	for range tags {
		e.Tags = append(e.Tags, cleanText(r.string(), false))
	}

	if r.err != nil {
		return Entry{}, fmt.Errorf("decode content info: %w", r.err)
	}
	if !t.Valid() {
		return Entry{}, fmt.Errorf("%w: content info with unknown type %d", ErrUpstream, uint8(t))
	}
	e.Type = t.String()
	return e, nil
}

// cleanText removes control characters, optionally keeping line breaks.
func cleanText(s string, multiline bool) string {
	return strings.TrimSpace(strings.Map(func(c rune) rune {
		if multiline && c == '\n' {
			return c
		}
		if unicode.IsControl(c) {
			return -1
		}
		return c
	}, s))
}

// webURL returns s if it is an absolute http or https URL, which makes it safe
// to offer as a link, and "" otherwise.
func webURL(s string) string {
	u, err := url.Parse(s)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	return u.String()
}

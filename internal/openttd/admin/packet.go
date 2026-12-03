package admin

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"io"
	"strings"
)

const (
	sizeFieldLen = 2
	typeFieldLen = 1
)

// packetBuilder assembles the body (type byte and payload) of an outgoing
// packet. The first error sticks and is reported by encodeFrame.
type packetBuilder struct {
	body []byte
	err  error
}

func newPacket(t packetType) *packetBuilder {
	return &packetBuilder{body: []byte{byte(t)}}
}

func (p *packetBuilder) uint8(v uint8) { p.body = append(p.body, v) }

func (p *packetBuilder) uint16(v uint16) { p.body = binary.LittleEndian.AppendUint16(p.body, v) }

func (p *packetBuilder) uint32(v uint32) { p.body = binary.LittleEndian.AppendUint32(p.body, v) }

func (p *packetBuilder) uint64(v uint64) { p.body = binary.LittleEndian.AppendUint64(p.body, v) }

func (p *packetBuilder) int64(v int64) { p.uint64(uint64(v)) }

func (p *packetBuilder) bool(v bool) {
	if v {
		p.uint8(1)
		return
	}
	p.uint8(0)
}

func (p *packetBuilder) bytes(v []byte) { p.body = append(p.body, v...) }

// string appends a NUL terminated string. The error does not quote the value,
// which may be sensitive.
func (p *packetBuilder) string(v string) {
	if strings.IndexByte(v, 0) >= 0 {
		if p.err == nil {
			p.err = fmt.Errorf("%w: string contains a NUL byte", ErrInvalidArgument)
		}
		return
	}
	p.body = append(p.body, v...)
	p.body = append(p.body, 0)
}

// packetReader decodes the payload of a received packet. Reading past the end
// records an error and yields zero values; check err once after decoding.
// Trailing bytes are ignored, as docs/admin_network.md asks for forward
// compatibility.
type packetReader struct {
	data []byte
	err  error
}

func newReader(payload []byte) *packetReader { return &packetReader{data: payload} }

func (r *packetReader) take(n int) []byte {
	if r.err != nil {
		return nil
	}
	if len(r.data) < n {
		r.err = fmt.Errorf("%w: truncated packet: need %d bytes, have %d", ErrProtocol, n, len(r.data))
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

func (r *packetReader) uint16() uint16 {
	if v := r.take(2); v != nil {
		return binary.LittleEndian.Uint16(v)
	}
	return 0
}

func (r *packetReader) uint32() uint32 {
	if v := r.take(4); v != nil {
		return binary.LittleEndian.Uint32(v)
	}
	return 0
}

func (r *packetReader) uint64() uint64 {
	if v := r.take(8); v != nil {
		return binary.LittleEndian.Uint64(v)
	}
	return 0
}

// int64 reads a signed value such as OpenTTD's Money, which is sent as the two's
// complement bits of a uint64.
func (r *packetReader) int64() int64 { return int64(r.uint64()) }

func (r *packetReader) bool() bool { return r.uint8() != 0 }

func (r *packetReader) bytes(dst []byte) { copy(dst, r.take(len(dst))) }

func (r *packetReader) string() string {
	if r.err != nil {
		return ""
	}
	end := bytes.IndexByte(r.data, 0)
	if end < 0 {
		r.err = fmt.Errorf("%w: unterminated string", ErrProtocol)
		return ""
	}
	v := string(r.data[:end])
	r.data = r.data[end+1:]
	return strings.ToValidUTF8(v, "�")
}

func (r *packetReader) remaining() int { return len(r.data) }

// encodeFrame turns a packet into the bytes to put on the wire. A non-nil
// cipher encrypts the body and advances the cipher state, so every returned
// frame must be sent, in order.
func encodeFrame(p *packetBuilder, c *sessionCipher) ([]byte, error) {
	if p.err != nil {
		return nil, p.err
	}
	size := sizeFieldLen + len(p.body)
	if c != nil {
		size += macLen
	}
	if size > maxPacketSize {
		return nil, fmt.Errorf("%w: packet of %d bytes exceeds the limit of %d", ErrInvalidArgument, size, maxPacketSize)
	}

	frame := binary.LittleEndian.AppendUint16(make([]byte, 0, size), uint16(size))
	if c == nil {
		return append(frame, p.body...), nil
	}
	mac, ciphertext, err := c.seal(p.body)
	if err != nil {
		return nil, err
	}
	frame = append(frame, mac[:]...)
	return append(frame, ciphertext...), nil
}

// readFrame reads one packet, decrypting it when a cipher is given. The size
// is validated before anything is allocated for the packet. Errors from r are
// returned wrapped; a clean end of stream between packets is io.EOF.
func readFrame(r io.Reader, c *sessionCipher) (packetType, []byte, error) {
	var header [sizeFieldLen]byte
	if _, err := io.ReadFull(r, header[:]); err != nil {
		return 0, nil, fmt.Errorf("read packet size: %w", err)
	}

	size := int(binary.LittleEndian.Uint16(header[:]))
	minSize := sizeFieldLen + typeFieldLen
	if c != nil {
		minSize += macLen
	}
	if size < minSize || size > maxPacketSize {
		return 0, nil, fmt.Errorf("%w: invalid packet size %d", ErrProtocol, size)
	}

	body := make([]byte, size-sizeFieldLen)
	if _, err := io.ReadFull(r, body); err != nil {
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		return 0, nil, fmt.Errorf("read packet body: %w", err)
	}
	if c != nil {
		plaintext, err := c.open(body[:macLen], body[macLen:])
		if err != nil {
			return 0, nil, err
		}
		body = plaintext
	}
	return packetType(body[0]), body[typeFieldLen:], nil
}

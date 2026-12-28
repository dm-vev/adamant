// Package java speaks the protocol of Minecraft: Java Edition over TCP:
// its frames (a VarInt length, then the packet, compressed with zlib past
// a threshold once SetCompression was sent, encrypted with AES-128-CFB8
// once encryption began), the handshake that picks the state of a
// connection, and the status a server list shows. A Listener answers the
// status of a server and hands logins to the server.
package java

import (
	"bufio"
	"bytes"
	"compress/zlib"
	"crypto/aes"
	"crypto/cipher"
	"errors"
	"fmt"
	"io"
	"net"
	"sync"
	"sync/atomic"
	"time"
)

// Limits of a connection.
const (
	// MaxPacket bounds a framed packet payload (21-bit VarInt limit: 2,097,151 bytes).
	MaxPacket = (1 << 21) - 1
	// maxUncompressedPacket bounds the decompressed payload length (8 MiB).
	maxUncompressedPacket = 8 << 20
	// maxC2SUncompressedPacket bounds decompressed inbound client-to-server packets (1 MiB).
	maxC2SUncompressedPacket = 1 << 20
	// maxString bounds a string of a packet, in UTF-16 units as the game
	// counts them, times three bytes.
	maxString = 32767 * 3
	// maxPooledBuf bounds reusable per-connection framing buffers.
	maxPooledBuf = 64 << 10
)

var (
	errVarInt = errors.New("java: VarInt longer than 5 bytes")
	errFrame  = errors.New("java: malformed frame")
)

var zlibWriterPool = sync.Pool{
	New: func() any {
		w, _ := zlib.NewWriterLevel(io.Discard, zlib.BestSpeed)
		return w
	},
}

type pooledZlibReader struct {
	src   bytes.Reader
	z     io.ReadCloser
	extra [1]byte
}

var zlibReaderPool sync.Pool

// Conn is a connection of the Java protocol: it reads and writes packets,
// each an ID and its fields.
type Conn struct {
	conn    net.Conn
	r       *bufio.Reader
	scratch []byte

	threshold       atomic.Int64 // -1 while compression is off
	maxUncompressed atomic.Int64

	writeMu     sync.Mutex
	encrypt     cipher.Stream
	decrypt     cipher.Stream
	writeBuf    []byte
	buffered    bool
	outBuf      []byte
	compressBuf bytes.Buffer
	idBuf       [5]byte
	dlBuf       [5]byte
}

// NewConn returns a Conn over c, without compression or encryption.
func NewConn(c net.Conn) *Conn {
	conn := &Conn{conn: c, r: bufio.NewReaderSize(c, 16<<10)}
	conn.threshold.Store(-1)
	conn.maxUncompressed.Store(maxUncompressedPacket)
	return conn
}

// SetMaxUncompressedPacket caps the decompressed payload size accepted by ReadPacket/ReadPacketMax.
func (c *Conn) SetMaxUncompressedPacket(n int) {
	if n <= 0 || n > maxUncompressedPacket {
		n = maxUncompressedPacket
	}
	c.maxUncompressed.Store(int64(n))
}

// SetCompression turns compression on for packets of threshold bytes or
// more, after the SetCompression packet of the login went out; a negative
// threshold turns it off.
func (c *Conn) SetCompression(threshold int) {
	c.writeMu.Lock()
	c.threshold.Store(int64(threshold))
	c.writeMu.Unlock()
}

// EnableEncryption encrypts both ways with AES-128-CFB8 under the shared
// secret of the login, which is also the IV.
func (c *Conn) EnableEncryption(secret []byte) error {
	return c.EnableEncryptionPair(secret, secret, secret, secret)
}

// EnableEncryptionPair encrypts inbound and outbound traffic with separate
// 16-byte AES-128-CFB8 keys and IVs (used by Java Edition 26.4+ X25519 login).
func (c *Conn) EnableEncryptionPair(inKey, inIV, outKey, outIV []byte) error {
	if len(inKey) != 16 || len(inIV) != 16 || len(outKey) != 16 || len(outIV) != 16 {
		return errors.New("java: AES-128-CFB8 keys and IVs must be 16 bytes")
	}
	inBlock, err := aes.NewCipher(inKey)
	if err != nil {
		return err
	}
	outBlock, err := aes.NewCipher(outKey)
	if err != nil {
		return err
	}
	c.writeMu.Lock()
	if c.encrypt != nil || c.decrypt != nil {
		c.writeMu.Unlock()
		return errors.New("java: encryption already enabled")
	}
	if err := c.flushLocked(); err != nil {
		c.writeMu.Unlock()
		return err
	}
	var src io.Reader = c.conn
	if buffered := c.r.Buffered(); buffered > 0 {
		peeked, err := c.r.Peek(buffered)
		if err != nil {
			c.writeMu.Unlock()
			return err
		}
		rem := make([]byte, buffered)
		copy(rem, peeked)
		src = io.MultiReader(bytes.NewReader(rem), c.conn)
	}
	c.encrypt = newCFB8(outBlock, outIV, false)
	c.decrypt = newCFB8(inBlock, inIV, true)
	c.r = bufio.NewReaderSize(cipher.StreamReader{S: c.decrypt, R: src}, 16<<10)
	c.writeMu.Unlock()
	return nil
}

// ReadPacket reads the next packet: its ID and its fields.
func (c *Conn) ReadPacket() (int32, []byte, error) {
	return c.ReadPacketMax(MaxPacket)
}

// ReadPacketMax reads the next packet enforcing maxSize on the framed wire length.
func (c *Conn) ReadPacketMax(maxSize int) (int32, []byte, error) {
	if maxSize <= 0 || maxSize > MaxPacket {
		maxSize = MaxPacket
	}
	size, _, err := readVarIntLimited(c.r, 3)
	if err != nil {
		return 0, nil, err
	}
	if size <= 0 || int(size) > maxSize {
		return 0, nil, errFrame
	}
	threshold := int(c.threshold.Load())
	maxUncomp := int(c.maxUncompressed.Load())
	if maxUncomp <= 0 {
		maxUncomp = maxUncompressedPacket
	}
	var frame []byte
	if threshold >= 0 {
		dataLength, dlLen, err := readVarIntLimited(c.r, int(size))
		if err != nil {
			return 0, nil, err
		}
		if dataLength < 0 || int(dataLength) > maxUncomp {
			return 0, nil, errFrame
		}
		restLen := int(size) - dlLen
		if dataLength == 0 {
			if restLen > maxUncomp {
				return 0, nil, errFrame
			}
			frame, err = readAll(c.r, restLen)
			if err != nil {
				return 0, nil, err
			}
		} else {
			if int(dataLength) < threshold {
				return 0, nil, errFrame
			}
			rest, err := c.readScratch(restLen)
			if err != nil {
				return 0, nil, err
			}
			frame, err = decompressFrame(rest, int(dataLength))
			if err != nil {
				return 0, nil, errFrame
			}
		}
	} else {
		if int(size) > maxUncomp {
			return 0, nil, errFrame
		}
		frame, err = readAll(c.r, int(size))
		if err != nil {
			return 0, nil, err
		}
	}
	id, n, err := decodeVarInt(frame)
	if err != nil {
		return 0, nil, errFrame
	}
	return id, frame[n:], nil
}

func (c *Conn) readScratch(n int) ([]byte, error) {
	const step = 16 << 10
	if n <= step {
		if cap(c.scratch) < n {
			c.scratch = make([]byte, n)
		}
		b := c.scratch[:n]
		_, err := io.ReadFull(c.r, b)
		return b, err
	}
	return readAll(c.r, n)
}

func decompressFrame(rest []byte, dataLength int) ([]byte, error) {
	pr, _ := zlibReaderPool.Get().(*pooledZlibReader)
	if pr == nil {
		pr = &pooledZlibReader{}
	}
	pr.src.Reset(rest)
	var err error
	if pr.z == nil {
		pr.z, err = zlib.NewReader(&pr.src)
	} else {
		err = pr.z.(zlib.Resetter).Reset(&pr.src, nil)
	}
	if err != nil {
		if pr.z != nil {
			_ = pr.z.Close()
			pr.z = nil
		}
		pr.src.Reset(nil)
		zlibReaderPool.Put(pr)
		return nil, err
	}
	frame, err := readAll(pr.z, dataLength)
	if err != nil {
		_ = pr.z.Close()
		pr.src.Reset(nil)
		zlibReaderPool.Put(pr)
		return nil, err
	}
	n, rerr := pr.z.Read(pr.extra[:])
	cerr := pr.z.Close()
	trailing := pr.src.Len()
	pr.src.Reset(nil)
	if cerr == nil {
		zlibReaderPool.Put(pr)
	}
	if n != 0 || !errors.Is(rerr, io.EOF) || cerr != nil || trailing != 0 {
		return nil, errFrame
	}
	return frame, nil
}

// readAll reads n bytes of r. It grows what it read as the bytes come
// rather than allocate n at once, so that a length no data follows costs
// the memory of the data alone.
func readAll(r io.Reader, n int) ([]byte, error) {
	const step = 16 << 10
	if n <= step {
		b := make([]byte, n)
		_, err := io.ReadFull(r, b)
		return b, err
	}
	var buf bytes.Buffer
	buf.Grow(step)
	if _, err := io.CopyN(&buf, r, int64(n)); err != nil {
		if err == io.EOF {
			err = io.ErrUnexpectedEOF
		}
		return nil, err
	}
	return buf.Bytes(), nil
}

// SetBuffered enables or disables write buffering for WritePacket. Disabling
// flushes any pending buffered bytes and returns any flush error.
func (c *Conn) SetBuffered(enabled bool) error {
	c.writeMu.Lock()
	c.buffered = enabled
	var err error
	if !enabled {
		err = c.flushLocked()
	}
	c.writeMu.Unlock()
	return err
}

// Flush writes any bytes buffered by SetBuffered(true) to the underlying conn.
func (c *Conn) Flush() error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()
	return c.flushLocked()
}

func (c *Conn) flushLocked() error {
	if len(c.outBuf) == 0 {
		return nil
	}
	_, err := c.conn.Write(c.outBuf)
	if cap(c.outBuf) <= maxPooledBuf {
		c.outBuf = c.outBuf[:0]
	} else {
		c.outBuf = nil
	}
	return err
}

// WritePacket writes a packet of an ID and its fields.
func (c *Conn) WritePacket(id int32, fields []byte) error {
	c.writeMu.Lock()
	defer c.writeMu.Unlock()

	idBytes := appendVarInt(c.idBuf[:0], id)
	bodyLen := len(idBytes) + len(fields)
	if bodyLen > maxUncompressedPacket {
		return errFrame
	}

	threshold := int(c.threshold.Load())
	buf := c.writeBuf[:0]
	switch {
	case threshold < 0:
		if bodyLen > MaxPacket {
			return errFrame
		}
		buf = appendVarInt(buf, int32(bodyLen))
		buf = append(buf, idBytes...)
		buf = append(buf, fields...)
	case bodyLen < threshold:
		if 1+bodyLen > MaxPacket {
			return errFrame
		}
		buf = appendVarInt(buf, int32(1+bodyLen))
		buf = append(buf, 0)
		buf = append(buf, idBytes...)
		buf = append(buf, fields...)
	default:
		c.compressBuf.Reset()
		w := zlibWriterPool.Get().(*zlib.Writer)
		w.Reset(&c.compressBuf)
		_, _ = w.Write(idBytes)
		_, _ = w.Write(fields)
		_ = w.Close()
		w.Reset(io.Discard)
		zlibWriterPool.Put(w)
		compressed := c.compressBuf.Bytes()
		dlBytes := appendVarInt(c.dlBuf[:0], int32(bodyLen))
		frameLen := len(dlBytes) + len(compressed)
		if frameLen > MaxPacket {
			if c.compressBuf.Cap() > maxPooledBuf {
				c.compressBuf = bytes.Buffer{}
			}
			return errFrame
		}
		buf = appendVarInt(buf, int32(frameLen))
		buf = append(buf, dlBytes...)
		buf = append(buf, compressed...)
		if c.compressBuf.Cap() > maxPooledBuf {
			c.compressBuf = bytes.Buffer{}
		}
	}
	if c.encrypt != nil {
		c.encrypt.XORKeyStream(buf, buf)
	}
	var err error
	if c.buffered {
		c.outBuf = append(c.outBuf, buf...)
		if len(c.outBuf) >= maxPooledBuf {
			err = c.flushLocked()
		}
	} else {
		_, err = c.conn.Write(buf)
	}
	if cap(buf) <= maxPooledBuf {
		c.writeBuf = buf[:0]
	} else {
		c.writeBuf = nil
	}
	return err
}

// SetDeadline sets the read and write deadlines associated with the connection.
func (c *Conn) SetDeadline(t time.Time) error { return c.conn.SetDeadline(t) }

// SetReadDeadline sets the read deadline associated with the connection.
func (c *Conn) SetReadDeadline(t time.Time) error { return c.conn.SetReadDeadline(t) }

// SetWriteDeadline sets the write deadline associated with the connection.
func (c *Conn) SetWriteDeadline(t time.Time) error { return c.conn.SetWriteDeadline(t) }

// Close closes the connection.
func (c *Conn) Close() error { return c.conn.Close() }

// RemoteAddr returns the address of the peer.
func (c *Conn) RemoteAddr() net.Addr { return c.conn.RemoteAddr() }

// readVarInt reads a VarInt: seven bits a byte, least significant first.
func readVarInt(r io.ByteReader) (int32, error) {
	var v uint32
	for i := 0; i < 5; i++ {
		b, err := r.ReadByte()
		if err != nil {
			return 0, err
		}
		v |= uint32(b&0x7f) << (7 * i)
		if b&0x80 == 0 {
			return int32(v), nil
		}
	}
	return 0, errVarInt
}

// readVarIntLimited reads a VarInt consuming at most limit bytes from r.
func readVarIntLimited(r io.ByteReader, limit int) (int32, int, error) {
	var v uint32
	maxBytes := min(5, limit)
	for i := range maxBytes {
		b, err := r.ReadByte()
		if err != nil {
			if err == io.EOF && i > 0 {
				return 0, 0, io.ErrUnexpectedEOF
			}
			return 0, 0, err
		}
		v |= uint32(b&0x7f) << (7 * i)
		if b&0x80 == 0 {
			return int32(v), i + 1, nil
		}
	}
	return 0, 0, errFrame
}

// decodeVarInt decodes a VarInt from b, returning the value and bytes consumed.
func decodeVarInt(b []byte) (int32, int, error) {
	var v uint32
	for i := range 5 {
		if i >= len(b) {
			return 0, 0, io.EOF
		}
		c := b[i]
		v |= uint32(c&0x7f) << (7 * i)
		if c&0x80 == 0 {
			return int32(v), i + 1, nil
		}
	}
	return 0, 0, errVarInt
}

// appendVarInt appends a VarInt.
func appendVarInt(b []byte, v int32) []byte {
	u := uint32(v)
	for u >= 0x80 {
		b = append(b, byte(u)|0x80)
		u >>= 7
	}
	return append(b, byte(u))
}

// cfb8 is AES in CFB mode of 8-bit segments, as the protocol encrypts:
// each byte goes through the block cipher alone. buf holds a 32-byte sliding
// window so shifting occurs once per 16 bytes instead of once per byte.
type cfb8 struct {
	block   cipher.Block
	buf     [32]byte
	tmp     [16]byte
	pos     int
	decrypt bool
}

func newCFB8(block cipher.Block, iv []byte, decrypt bool) *cfb8 {
	c := &cfb8{block: block, decrypt: decrypt}
	copy(c.buf[:16], iv)
	return c
}

func (c *cfb8) XORKeyStream(dst, src []byte) {
	if len(src) == 0 {
		return
	}
	_ = dst[len(src)-1]
	pos := c.pos
	if c.decrypt {
		for i, in := range src {
			c.block.Encrypt(c.tmp[:], c.buf[pos:pos+16])
			dst[i] = in ^ c.tmp[0]
			c.buf[pos+16] = in
			pos++
			if pos == 16 {
				copy(c.buf[:16], c.buf[16:32])
				pos = 0
			}
		}
	} else {
		for i, in := range src {
			c.block.Encrypt(c.tmp[:], c.buf[pos:pos+16])
			out := in ^ c.tmp[0]
			dst[i] = out
			c.buf[pos+16] = out
			pos++
			if pos == 16 {
				copy(c.buf[:16], c.buf[16:32])
				pos = 0
			}
		}
	}
	c.pos = pos
}

// fmtErr wraps an error of a connection with its state.
func fmtErr(state string, err error) error { return fmt.Errorf("java: %s: %w", state, err) }

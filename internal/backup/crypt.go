package backup

import (
	"bufio"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"

	"golang.org/x/crypto/argon2"
)

// Encrypted file layout (all integers big-endian):
//
//	magic     8 bytes  "SSHCABBK"
//	version   1 byte   1
//	time      4 bytes  Argon2id passes
//	memory    4 bytes  Argon2id memory in KiB
//	threads   1 byte   Argon2id lanes
//	salt     16 bytes
//	metaLen   2 bytes
//	meta      metaLen bytes of JSON (Meta), readable without the password
//	chunks    repeated: uint32 length (high bit set on the last chunk),
//	          then AES-256-GCM ciphertext of up to chunkSize bytes
//
// The key is Argon2id(password, salt). Each chunk's nonce is its index plus
// the last-chunk flag, and every chunk authenticates the whole header, so
// changing the metadata, reordering, dropping or truncating chunks fails
// decryption. The plaintext is a gzip-compressed tar archive.
const (
	magic      = "SSHCABBK"
	formatV1   = 1
	saltLen    = 16
	chunkSize  = 64 << 10
	lastFlag   = 1 << 31
	maxMetaLen = 16 << 10

	argonTime    = 3
	argonMemory  = 64 << 10 // KiB
	argonThreads = 4
)

// Errors returned while reading a backup.
var (
	ErrNotBackup     = errors.New("this is not an SSHCab backup file")
	ErrWrongPassword = errors.New("wrong password, or the backup file is damaged")
	ErrDamaged       = errors.New("the backup file is damaged or incomplete")
)

// Meta is stored unencrypted in the header (but authenticated), so backups
// can be listed without their password.
type Meta struct {
	CreatedAt     string `json:"created_at"` // RFC 3339
	AppVersion    string `json:"app_version"`
	IncludesFiles bool   `json:"includes_files"`
	Files         int    `json:"files"`
}

func deriveKey(password string, salt []byte, t, m uint32, p uint8) cipher.AEAD {
	key := argon2.IDKey([]byte(password), salt, t, m, p, 32)
	block, _ := aes.NewCipher(key) // 32-byte key: cannot fail
	aead, _ := cipher.NewGCM(block)
	return aead
}

func nonce(aead cipher.AEAD, index uint64, last bool) []byte {
	n := make([]byte, aead.NonceSize())
	binary.BigEndian.PutUint64(n, index)
	if last {
		n[len(n)-1] = 1
	}
	return n
}

// encWriter encrypts everything written to it. Close writes the last chunk;
// it does not close the underlying writer.
type encWriter struct {
	w      io.Writer
	aead   cipher.AEAD
	header []byte
	buf    []byte
	index  uint64
	closed bool
}

func newEncWriter(w io.Writer, password string, meta Meta) (*encWriter, error) {
	mj, err := json.Marshal(meta)
	if err != nil {
		return nil, err
	}
	salt := make([]byte, saltLen)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	h := make([]byte, 0, 36+len(mj))
	h = append(h, magic...)
	h = append(h, formatV1)
	h = binary.BigEndian.AppendUint32(h, argonTime)
	h = binary.BigEndian.AppendUint32(h, argonMemory)
	h = append(h, argonThreads)
	h = append(h, salt...)
	h = binary.BigEndian.AppendUint16(h, uint16(len(mj))) //nolint:gosec // meta is a few hundred bytes
	h = append(h, mj...)
	if _, err := w.Write(h); err != nil {
		return nil, err
	}
	return &encWriter{w: w, aead: deriveKey(password, salt, argonTime, argonMemory, argonThreads),
		header: h, buf: make([]byte, 0, chunkSize)}, nil
}

func (e *encWriter) Write(p []byte) (int, error) {
	n := 0
	for len(p) > 0 {
		// A full buffer is flushed only once more data arrives, so the
		// last chunk is never empty unless the whole stream is.
		if len(e.buf) == chunkSize {
			if err := e.flush(false); err != nil {
				return n, err
			}
		}
		k := min(chunkSize-len(e.buf), len(p))
		e.buf = append(e.buf, p[:k]...)
		p, n = p[k:], n+k
	}
	return n, nil
}

func (e *encWriter) flush(last bool) error {
	if !last && len(e.buf) < chunkSize {
		return nil
	}
	// The key is unique per file (random salt), so a counter nonce is safe.
	ct := e.aead.Seal(nil, nonce(e.aead, e.index, last), e.buf, e.header) //nolint:gosec // G407: counter nonce, see above
	l := uint32(len(ct))                                                  //nolint:gosec // at most chunkSize+16
	if last {
		l |= lastFlag
	}
	var lb [4]byte
	binary.BigEndian.PutUint32(lb[:], l)
	if _, err := e.w.Write(lb[:]); err != nil {
		return err
	}
	if _, err := e.w.Write(ct); err != nil {
		return err
	}
	e.index++
	e.buf = e.buf[:0]
	return nil
}

func (e *encWriter) Close() error {
	if e.closed {
		return nil
	}
	e.closed = true
	return e.flush(true)
}

// header is a parsed file header: the raw bytes (authenticated with every
// chunk), the metadata and the key derivation parameters.
type header struct {
	raw     []byte
	meta    Meta
	salt    []byte
	time    uint32
	memory  uint32
	threads uint8
}

// readHeader reads and validates the header.
func readHeader(r io.Reader) (header, error) {
	var h header
	fixed := make([]byte, len(magic)+1+4+4+1+saltLen+2)
	if _, err := io.ReadFull(r, fixed); err != nil {
		return h, ErrNotBackup
	}
	if string(fixed[:len(magic)]) != magic {
		return h, ErrNotBackup
	}
	b := fixed[len(magic):]
	if b[0] != formatV1 {
		return h, fmt.Errorf("unsupported backup format version %d", b[0])
	}
	h.time = binary.BigEndian.Uint32(b[1:5])
	h.memory = binary.BigEndian.Uint32(b[5:9])
	h.threads = b[9]
	h.salt = b[10 : 10+saltLen]
	ml := int(binary.BigEndian.Uint16(b[10+saltLen:]))
	// Refuse parameters that would make a crafted file exhaust the host.
	if h.time < 1 || h.time > 16 || h.memory < 8<<10 || h.memory > 1<<20 || h.threads < 1 || h.threads > 64 || ml > maxMetaLen {
		return h, ErrNotBackup
	}
	mj := make([]byte, ml)
	if _, err := io.ReadFull(r, mj); err != nil {
		return h, ErrNotBackup
	}
	if err := json.Unmarshal(mj, &h.meta); err != nil {
		return h, ErrNotBackup
	}
	h.raw = append(fixed, mj...)
	return h, nil
}

// decReader decrypts a backup stream chunk by chunk. It returns
// ErrWrongPassword if the first chunk does not decrypt and ErrDamaged for
// any later problem, including a missing last chunk.
type decReader struct {
	r     *bufio.Reader
	aead  cipher.AEAD
	h     header
	index uint64
	buf   []byte
	ct    []byte
	done  bool
	err   error
}

func newDecReader(r io.Reader, password string) (*decReader, Meta, error) {
	br := bufio.NewReaderSize(r, chunkSize+64)
	h, err := readHeader(br)
	if err != nil {
		return nil, Meta{}, err
	}
	return &decReader{r: br, h: h, aead: deriveKey(password, h.salt, h.time, h.memory, h.threads),
		ct: make([]byte, chunkSize+64)}, h.meta, nil
}

func (d *decReader) fail(err error) error {
	if d.index == 0 && errors.Is(err, ErrDamaged) {
		err = ErrWrongPassword
	}
	d.err = err
	return err
}

func (d *decReader) next() error {
	var lb [4]byte
	if _, err := io.ReadFull(d.r, lb[:]); err != nil {
		return d.fail(ErrDamaged)
	}
	l := binary.BigEndian.Uint32(lb[:])
	last := l&lastFlag != 0
	l &^= lastFlag
	if l < uint32(d.aead.Overhead()) || l > chunkSize+uint32(d.aead.Overhead()) { //nolint:gosec // constant
		return d.fail(ErrDamaged)
	}
	ct := d.ct[:l]
	if _, err := io.ReadFull(d.r, ct); err != nil {
		return d.fail(ErrDamaged)
	}
	pt, err := d.aead.Open(ct[:0], nonce(d.aead, d.index, last), ct, d.h.raw)
	if err != nil {
		return d.fail(ErrDamaged)
	}
	d.index++
	d.buf = pt
	if last {
		if _, err := d.r.ReadByte(); err != io.EOF {
			return d.fail(ErrDamaged) // data after the last chunk
		}
		d.done = true
	}
	return nil
}

func (d *decReader) Read(p []byte) (int, error) {
	for len(d.buf) == 0 {
		if d.err != nil {
			return 0, d.err
		}
		if d.done {
			return 0, io.EOF
		}
		if err := d.next(); err != nil {
			return 0, err
		}
	}
	n := copy(p, d.buf)
	d.buf = d.buf[n:]
	return n, nil
}

// ReadMeta returns the metadata of a backup without decrypting it.
func ReadMeta(r io.Reader) (Meta, error) {
	h, err := readHeader(r)
	return h.meta, err
}

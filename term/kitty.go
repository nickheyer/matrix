package term

import (
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"strconv"
)

// KittyEncodeOptions configures Kitty Graphics Protocol image transmission.
type KittyEncodeOptions struct {
	ID       uint32 // Non-zero image identifier for diffed replacement & deletion
	Cols     int    // Target display width in terminal cells (0 = terminal native)
	Rows     int    // Target display height in terminal cells (0 = terminal native)
	Compress bool   // Compress RGBA payload with RFC 1950 zlib (o=z)
	Quiet    int    // 0 = normal, 1 = suppress OK, 2 = suppress OK and errors
}

// EncodeKittyImage encodes pb as a Kitty Graphics Protocol APC sequence (4096-byte base64 chunks).
func EncodeKittyImage(pb *PixelBuffer, opts KittyEncodeOptions) []byte {
	return AppendKittyImage(nil, pb, opts)
}

// AppendKittyImage appends a Kitty Graphics Protocol transmission + display sequence (a=T, f=32, C=1)
// onto dst, splitting base64 payloads into 4096-byte chunks per the Kitty spec.
func AppendKittyImage(dst []byte, pb *PixelBuffer, opts KittyEncodeOptions) []byte {
	if pb == nil || pb.Width <= 0 || pb.Height <= 0 || len(pb.Pix) < pb.Width*pb.Height*4 {
		return dst
	}

	raw := pb.Pix[:pb.Width*pb.Height*4]
	compressed := false
	if opts.Compress {
		var zbuf bytes.Buffer
		zw := zlib.NewWriter(&zbuf)
		_, wErr := zw.Write(raw)
		cErr := zw.Close()
		if wErr == nil && cErr == nil && zbuf.Len() < len(raw) {
			raw = zbuf.Bytes()
			compressed = true
		}
	}

	encLen := base64.StdEncoding.EncodedLen(len(raw))
	b64 := make([]byte, encLen)
	base64.StdEncoding.Encode(b64, raw)

	const chunkSize = 4096
	for off := 0; off < len(b64); off += chunkSize {
		end := off + chunkSize
		more := 1
		if end >= len(b64) {
			end = len(b64)
			more = 0
		}

		dst = append(dst, "\x1b_G"...)
		if off == 0 {
			dst = append(dst, "a=T,f=32,s="...)
			dst = strconv.AppendInt(dst, int64(pb.Width), 10)
			dst = append(dst, ",v="...)
			dst = strconv.AppendInt(dst, int64(pb.Height), 10)
			if opts.Cols > 0 {
				dst = append(dst, ",c="...)
				dst = strconv.AppendInt(dst, int64(opts.Cols), 10)
			}
			if opts.Rows > 0 {
				dst = append(dst, ",r="...)
				dst = strconv.AppendInt(dst, int64(opts.Rows), 10)
			}
			if opts.ID > 0 {
				dst = append(dst, ",i="...)
				dst = strconv.AppendUint(dst, uint64(opts.ID), 10)
			}
			if compressed {
				dst = append(dst, ",o=z"...)
			}
			// C=1 prevents the terminal from advancing the cursor after displaying the image.
			dst = append(dst, ",C=1"...)
			if opts.Quiet > 0 {
				dst = append(dst, ",q="...)
				dst = strconv.AppendInt(dst, int64(opts.Quiet), 10)
			}
			dst = append(dst, ",m="...)
			dst = append(dst, byte('0'+more))
		} else {
			dst = append(dst, "m="...)
			dst = append(dst, byte('0'+more))
			if opts.Quiet > 0 {
				dst = append(dst, ",q="...)
				dst = strconv.AppendInt(dst, int64(opts.Quiet), 10)
			}
		}
		dst = append(dst, ';')
		dst = append(dst, b64[off:end]...)
		dst = append(dst, "\x1b\\"...)
	}
	return dst
}

// AppendKittyDelete appends a Kitty Graphics delete-by-ID command (quiet mode q=2).
func AppendKittyDelete(dst []byte, id uint32) []byte {
	if id == 0 {
		return dst
	}
	dst = append(dst, "\x1b_Ga=d,d=i,i="...)
	dst = strconv.AppendUint(dst, uint64(id), 10)
	dst = append(dst, ",q=2\x1b\\"...)
	return dst
}

// AppendKittyDeleteAll appends a Kitty Graphics delete-all-placements command (quiet mode q=2).
func AppendKittyDeleteAll(dst []byte) []byte {
	return append(dst, "\x1b_Ga=d,d=A,q=2\x1b\\"...)
}

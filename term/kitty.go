package term

import (
	"bytes"
	"compress/zlib"
	"encoding/base64"
	"slices"
	"strconv"
	"sync"
)

// KittyEncodeOptions configures Kitty Graphics Protocol image transmission.
type KittyEncodeOptions struct {
	ID       uint32 // Non-zero image identifier for diffed replacement & deletion
	Cols     int    // Target display width in terminal cells (0 = terminal native)
	Rows     int    // Target display height in terminal cells (0 = terminal native)
	ZIndex   int32  // Stacking order (0 = default above text; >0 = layered above lower z placements)
	Compress bool   // Compress RGBA payload with RFC 1950 zlib (o=z)
	Quiet    int    // 0 = normal, 1 = suppress OK, 2 = suppress OK and errors
}

// KittyPlaceOptions configures a Kitty Graphics Protocol placement (a=p) of an already
// transmitted image. Placements are identified by the (ImageID, PlacementID) pair: putting the
// same pair again atomically moves/replaces that placement without retransmitting pixels.
type KittyPlaceOptions struct {
	ImageID     uint32 // Stored image identifier (i=)
	PlacementID uint32 // Placement identifier (p=); always use >= 1 so terminals can address it
	Cols        int    // Display width in terminal cells (c=)
	Rows        int    // Display height in terminal cells (r=)
	ZIndex      int32  // Stacking order (z=)
	// Source crop in image pixels (x=, y=, w=, h=). A zero SrcW or SrcH shows the entire image.
	SrcX, SrcY, SrcW, SrcH int
}

type pooledZlibEncoder struct {
	buf bytes.Buffer
	zw  *zlib.Writer
}

var kittyZlibPool = sync.Pool{
	New: func() any {
		enc := &pooledZlibEncoder{}
		zw, _ := zlib.NewWriterLevel(&enc.buf, zlib.BestSpeed)
		enc.zw = zw
		return enc
	},
}

const (
	// kittyChunkB64 is the maximum base64 payload per APC chunk mandated by the Kitty spec.
	kittyChunkB64 = 4096
	// kittyChunkRaw is the raw byte count that encodes to exactly kittyChunkB64 base64 bytes
	// (a multiple of 3, so only the final chunk can carry '=' padding).
	kittyChunkRaw = kittyChunkB64 / 4 * 3
)

// EncodeKittyImage encodes pb as a Kitty Graphics Protocol APC sequence (4096-byte base64 chunks).
func EncodeKittyImage(pb *PixelBuffer, opts KittyEncodeOptions) []byte {
	return AppendKittyImage(nil, pb, opts)
}

// kittyCompress deflates raw with a pooled zlib encoder. It returns the pooled encoder (to be
// released with kittyReleaseZlib once the returned payload is no longer referenced) and the
// compressed payload, or (nil, raw) when compression would not shrink the payload.
func kittyCompress(raw []byte) (*pooledZlibEncoder, []byte, bool) {
	zenc := kittyZlibPool.Get().(*pooledZlibEncoder)
	zenc.buf.Reset()
	zenc.zw.Reset(&zenc.buf)
	_, wErr := zenc.zw.Write(raw)
	cErr := zenc.zw.Close()
	if wErr == nil && cErr == nil && zenc.buf.Len() < len(raw) {
		return zenc, zenc.buf.Bytes(), true
	}
	kittyReleaseZlib(zenc)
	return nil, raw, false
}

func kittyReleaseZlib(zenc *pooledZlibEncoder) {
	if zenc != nil && zenc.buf.Cap() <= 1<<20 {
		kittyZlibPool.Put(zenc)
	}
}

// appendKittyChunks appends payload as base64 APC chunks. header holds the control keys of the
// first chunk (without the trailing m= key); continuation chunks carry only m=1 / m=0 per spec.
// Base64 is encoded straight into dst, so no intermediate buffer is allocated.
func appendKittyChunks(dst, header, payload []byte) []byte {
	for off := 0; ; off += kittyChunkRaw {
		end := min(off+kittyChunkRaw, len(payload))
		more := byte('0')
		if end < len(payload) {
			more = '1'
		}
		dst = append(dst, "\x1b_G"...)
		if off == 0 {
			dst = append(dst, header...)
			dst = append(dst, ",m="...)
		} else {
			dst = append(dst, "m="...)
		}
		dst = append(dst, more, ';')
		n := base64.StdEncoding.EncodedLen(end - off)
		dst = slices.Grow(dst, n)
		base64.StdEncoding.Encode(dst[len(dst):len(dst)+n], payload[off:end])
		dst = dst[:len(dst)+n]
		dst = append(dst, "\x1b\\"...)
		if end >= len(payload) {
			return dst
		}
	}
}

// AppendKittyImage appends a Kitty Graphics Protocol transmission + display sequence (a=T, f=32, C=1)
// onto dst, splitting base64 payloads into 4096-byte chunks per the Kitty spec.
func AppendKittyImage(dst []byte, pb *PixelBuffer, opts KittyEncodeOptions) []byte {
	if pb == nil || pb.Width <= 0 || pb.Height <= 0 || len(pb.Pix) < pb.Width*pb.Height*4 {
		return dst
	}

	raw := pb.Pix[:pb.Width*pb.Height*4]
	compressed := false
	var zenc *pooledZlibEncoder
	if opts.Compress {
		zenc, raw, compressed = kittyCompress(raw)
	}

	var hdrBuf [128]byte
	hdr := append(hdrBuf[:0], "a=T,f=32,s="...)
	hdr = strconv.AppendInt(hdr, int64(pb.Width), 10)
	hdr = append(hdr, ",v="...)
	hdr = strconv.AppendInt(hdr, int64(pb.Height), 10)
	if opts.Cols > 0 {
		hdr = append(hdr, ",c="...)
		hdr = strconv.AppendInt(hdr, int64(opts.Cols), 10)
	}
	if opts.Rows > 0 {
		hdr = append(hdr, ",r="...)
		hdr = strconv.AppendInt(hdr, int64(opts.Rows), 10)
	}
	if opts.ID > 0 {
		hdr = append(hdr, ",i="...)
		hdr = strconv.AppendUint(hdr, uint64(opts.ID), 10)
	}
	if opts.ZIndex != 0 {
		hdr = append(hdr, ",z="...)
		hdr = strconv.AppendInt(hdr, int64(opts.ZIndex), 10)
	}
	if compressed {
		hdr = append(hdr, ",o=z"...)
	}
	// C=1 prevents the terminal from advancing the cursor after displaying the image.
	hdr = append(hdr, ",C=1"...)
	if opts.Quiet > 0 {
		hdr = append(hdr, ",q="...)
		hdr = strconv.AppendInt(hdr, int64(opts.Quiet), 10)
	}

	dst = appendKittyChunks(dst, hdr, raw)
	kittyReleaseZlib(zenc)
	return dst
}

// AppendKittyTransmit appends a transmit-only command (a=t, f=32, q=1) that stores pb in the
// terminal under image id WITHOUT displaying it; AppendKittyPlace then shows it any number of
// times. When compress is set the RGBA payload is zlib-deflated (o=z) if that makes it smaller.
//
// q=1 suppresses the terminal's OK acknowledgement but keeps error replies (for example kitty's
// EINVAL for an image larger than 10000 px), which arrive as [KittyGraphicsEvent] input.
func AppendKittyTransmit(dst []byte, pb *PixelBuffer, id uint32, compress bool) []byte {
	if id == 0 || pb == nil || pb.Width <= 0 || pb.Height <= 0 || len(pb.Pix) < pb.Width*pb.Height*4 {
		return dst
	}
	raw := pb.Pix[:pb.Width*pb.Height*4]
	compressed := false
	var zenc *pooledZlibEncoder
	if compress {
		zenc, raw, compressed = kittyCompress(raw)
	}

	var hdrBuf [96]byte
	hdr := append(hdrBuf[:0], "a=t,f=32,s="...)
	hdr = strconv.AppendInt(hdr, int64(pb.Width), 10)
	hdr = append(hdr, ",v="...)
	hdr = strconv.AppendInt(hdr, int64(pb.Height), 10)
	hdr = append(hdr, ",i="...)
	hdr = strconv.AppendUint(hdr, uint64(id), 10)
	if compressed {
		hdr = append(hdr, ",o=z"...)
	}
	hdr = append(hdr, ",q=1"...)

	dst = appendKittyChunks(dst, hdr, raw)
	kittyReleaseZlib(zenc)
	return dst
}

// AppendKittyPlace appends a placement command (a=p, C=1, q=1) displaying a previously
// transmitted image at the current cursor position.
//
// q=1 keeps the terminal silent on success but makes it report a failed placement (ENOENT when
// it no longer stores the image) as a [KittyGraphicsEvent], which is how a lost image store is
// detected and healed.
func AppendKittyPlace(dst []byte, opts KittyPlaceOptions) []byte {
	if opts.ImageID == 0 {
		return dst
	}
	dst = append(dst, "\x1b_Ga=p,i="...)
	dst = strconv.AppendUint(dst, uint64(opts.ImageID), 10)
	if opts.PlacementID > 0 {
		dst = append(dst, ",p="...)
		dst = strconv.AppendUint(dst, uint64(opts.PlacementID), 10)
	}
	if opts.SrcW > 0 && opts.SrcH > 0 {
		dst = append(dst, ",x="...)
		dst = strconv.AppendInt(dst, int64(opts.SrcX), 10)
		dst = append(dst, ",y="...)
		dst = strconv.AppendInt(dst, int64(opts.SrcY), 10)
		dst = append(dst, ",w="...)
		dst = strconv.AppendInt(dst, int64(opts.SrcW), 10)
		dst = append(dst, ",h="...)
		dst = strconv.AppendInt(dst, int64(opts.SrcH), 10)
	}
	if opts.Cols > 0 {
		dst = append(dst, ",c="...)
		dst = strconv.AppendInt(dst, int64(opts.Cols), 10)
	}
	if opts.Rows > 0 {
		dst = append(dst, ",r="...)
		dst = strconv.AppendInt(dst, int64(opts.Rows), 10)
	}
	if opts.ZIndex != 0 {
		dst = append(dst, ",z="...)
		dst = strconv.AppendInt(dst, int64(opts.ZIndex), 10)
	}
	dst = append(dst, ",C=1,q=1\x1b\\"...)
	return dst
}

// AppendKittyDeletePlacement appends a delete command for exactly one placement (d=i with p=),
// leaving the stored image data and its other placements untouched.
func AppendKittyDeletePlacement(dst []byte, imageID, placementID uint32) []byte {
	if imageID == 0 || placementID == 0 {
		return dst
	}
	dst = append(dst, "\x1b_Ga=d,d=i,i="...)
	dst = strconv.AppendUint(dst, uint64(imageID), 10)
	dst = append(dst, ",p="...)
	dst = strconv.AppendUint(dst, uint64(placementID), 10)
	dst = append(dst, ",q=2\x1b\\"...)
	return dst
}

// AppendKittyDelete appends a Kitty Graphics delete-and-free-by-ID command (d=I, quiet mode q=2)
// so removed placements also release their pixel storage from Kitty's GPU/RAM quota immediately.
func AppendKittyDelete(dst []byte, id uint32) []byte {
	if id == 0 {
		return dst
	}
	dst = append(dst, "\x1b_Ga=d,d=I,i="...)
	dst = strconv.AppendUint(dst, uint64(id), 10)
	dst = append(dst, ",q=2\x1b\\"...)
	return dst
}

// AppendKittyDeleteAll appends a Kitty Graphics delete-all-placements command (quiet mode q=2).
func AppendKittyDeleteAll(dst []byte) []byte {
	return append(dst, "\x1b_Ga=d,d=A,q=2\x1b\\"...)
}

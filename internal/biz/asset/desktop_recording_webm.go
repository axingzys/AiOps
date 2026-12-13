package asset

import (
	"bufio"
	"bytes"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math"
	"os"
	"path/filepath"
)

const (
	ebmlIDHeader          uint32 = 0x1A45DFA3
	ebmlIDSegment         uint32 = 0x18538067
	ebmlIDSeekHead        uint32 = 0x114D9B74
	ebmlIDSeek            uint32 = 0x4DBB
	ebmlIDSeekID          uint32 = 0x53AB
	ebmlIDSeekPosition    uint32 = 0x53AC
	ebmlIDInfo            uint32 = 0x1549A966
	ebmlIDTimecodeScale   uint32 = 0x2AD7B1
	ebmlIDDuration        uint32 = 0x4489
	ebmlIDTracks          uint32 = 0x1654AE6B
	ebmlIDTrackEntry      uint32 = 0xAE
	ebmlIDTrackNumber     uint32 = 0xD7
	ebmlIDTrackType       uint32 = 0x83
	ebmlIDCluster         uint32 = 0x1F43B675
	ebmlIDClusterTimecode uint32 = 0xE7
	ebmlIDSimpleBlock     uint32 = 0xA3
	ebmlIDBlockGroup      uint32 = 0xA0
	ebmlIDBlock           uint32 = 0xA1
	ebmlIDBlockDuration   uint32 = 0x9B
	ebmlIDReferenceBlock  uint32 = 0xFB
	ebmlIDCues            uint32 = 0x1C53BB6B
	ebmlIDCuePoint        uint32 = 0xBB
	ebmlIDCueTime         uint32 = 0xB3
	ebmlIDCueTrackPos     uint32 = 0xB7
	ebmlIDCueTrack        uint32 = 0xF7
	ebmlIDCueClusterPos   uint32 = 0xF1
	ebmlIDCueRelativePos  uint32 = 0xF0
	ebmlIDVoid            uint32 = 0xEC
	ebmlIDCRC32           uint32 = 0xBF
	ebmlIDTags            uint32 = 0x1254C367
	ebmlIDChapters        uint32 = 0x1043A770
	ebmlIDAttachments     uint32 = 0x1941A469

	defaultWebMTimecodeScale uint64 = 1_000_000 // 1 ms
	maxWebMMetadataElement   int64  = 2 * 1024 * 1024
)

var errNotIndexableWebM = errors.New("not an indexable webm stream")

type webmFinalizeResult struct {
	Indexed       bool
	Rewritten     bool
	TruncatedTail bool
	DurationMs    int64
	NewSize       int64
}

type webmCueEntry struct {
	absTC             int64
	trackNum          uint64
	relOffsetInData   uint64
	isKeyframe        bool
}

type webmClusterSpan struct {
	payloadOffset int64
	payloadSize   int64
	knownSize     bool
	relSegOffset  uint64
	headerBytes   []byte
	cues          []webmCueEntry
	firstBlock    *webmCueEntry
}

// finalizeWebMContainer scans a browser-recorded WebM file and, when it is a
// valid Matroska/WebM stream with at least one media block, rewrites the EBML
// container headers atomically so Segment/Cluster sizes are concrete, trailing
// truncated fragments are trimmed, Info.Duration is populated, and SeekHead +
// Cues seek tables are present. Non-WebM payloads (such as synthetic unit-test
// stubs) return Indexed=false without modifying the file.
func finalizeWebMContainer(path string) (webmFinalizeResult, error) {
	src, err := os.Open(path)
	if err != nil {
		return webmFinalizeResult{}, err
	}
	defer src.Close()

	stat, err := src.Stat()
	if err != nil {
		return webmFinalizeResult{}, err
	}
	fileSize := stat.Size()
	if fileSize < 16 {
		return webmFinalizeResult{NewSize: fileSize}, nil
	}

	plan, err := scanWebMContainer(src, fileSize)
	if errors.Is(err, errNotIndexableWebM) {
		return webmFinalizeResult{NewSize: fileSize}, nil
	}
	if err != nil {
		return webmFinalizeResult{}, err
	}
	if plan.alreadyIndexed {
		return webmFinalizeResult{
			Indexed:       true,
			Rewritten:     false,
			TruncatedTail: false,
			DurationMs:    plan.durationMs,
			NewSize:       fileSize,
		}, nil
	}

	newSize, err := rewriteIndexedWebM(path, src, plan)
	if err != nil {
		return webmFinalizeResult{}, err
	}
	return webmFinalizeResult{
		Indexed:       true,
		Rewritten:     true,
		TruncatedTail: plan.truncatedTail,
		DurationMs:    plan.durationMs,
		NewSize:       newSize,
	}, nil
}

type webmContainerPlan struct {
	ebmlHeaderBytes    []byte
	infoChildren       []byte
	tracksElementBytes []byte
	timecodeScale      uint64
	defaultTrack       uint64
	clusters           []webmClusterSpan
	durationTicks      float64
	durationMs         int64
	truncatedTail      bool
	alreadyIndexed     bool
}

func scanWebMContainer(r io.ReaderAt, fileSize int64) (*webmContainerPlan, error) {
	ebmlID, ebmlSize, ebmlDataPos, err := readHeaderAt(r, 0, fileSize)
	if err != nil || ebmlID != ebmlIDHeader || ebmlSize <= 0 || ebmlSize > 4096 || ebmlDataPos+ebmlSize >= fileSize {
		return nil, errNotIndexableWebM
	}
	segPos := ebmlDataPos + ebmlSize
	segID, segSize, segDataPos, err := readHeaderAt(r, segPos, fileSize)
	if err != nil || segID != ebmlIDSegment {
		return nil, errNotIndexableWebM
	}

	ebmlHeaderBytes := make([]byte, segPos)
	if _, err := r.ReadAt(ebmlHeaderBytes, 0); err != nil {
		return nil, err
	}

	segEnd := fileSize
	truncatedTail := false
	if segSize >= 0 {
		if segDataPos+segSize > fileSize {
			truncatedTail = true
		} else {
			segEnd = segDataPos + segSize
		}
	}

	plan := &webmContainerPlan{
		ebmlHeaderBytes: ebmlHeaderBytes,
		timecodeScale:   defaultWebMTimecodeScale,
		defaultTrack:    1,
		truncatedTail:   truncatedTail,
	}

	var (
		hasInfo             bool
		hasTracks           bool
		hadDuration         bool
		hadCues             bool
		allClustersConcrete = true
		blockCount          int
		maxBlockTC          int64
		prevBlockTC         int64
		maxBlockDur         uint64
	)

	pos := segDataPos
	for pos < segEnd {
		eid, esz, dataPos, herr := readHeaderAt(r, pos, segEnd)
		if herr != nil {
			plan.truncatedTail = true
			break
		}

		switch eid {
		case ebmlIDInfo:
			if esz <= 0 || esz > maxWebMMetadataElement || dataPos+esz > segEnd {
				plan.truncatedTail = true
				pos = segEnd
				continue
			}
			raw := make([]byte, esz)
			if _, err := r.ReadAt(raw, dataPos); err != nil {
				return nil, err
			}
			scale, foundDur, stripped, perr := parseWebMInfoPayload(raw)
			if perr != nil {
				return nil, errNotIndexableWebM
			}
			plan.timecodeScale = scale
			plan.infoChildren = stripped
			hadDuration = foundDur
			hasInfo = true
			pos = dataPos + esz

		case ebmlIDTracks:
			if esz <= 0 || esz > maxWebMMetadataElement || dataPos+esz > segEnd {
				plan.truncatedTail = true
				pos = segEnd
				continue
			}
			elemLen := (dataPos - pos) + esz
			rawElem := make([]byte, elemLen)
			if _, err := r.ReadAt(rawElem, pos); err != nil {
				return nil, err
			}
			plan.tracksElementBytes = rawElem
			if trk := parseDefaultVideoTrack(rawElem[dataPos-pos:]); trk > 0 {
				plan.defaultTrack = trk
			}
			hasTracks = true
			pos = dataPos + esz

		case ebmlIDCues:
			if esz < 0 || dataPos+esz > segEnd {
				plan.truncatedTail = true
				pos = segEnd
				continue
			}
			hadCues = true
			pos = dataPos + esz

		case ebmlIDSeekHead, ebmlIDVoid, ebmlIDCRC32, ebmlIDTags, ebmlIDChapters, ebmlIDAttachments:
			if esz < 0 || dataPos+esz > segEnd {
				plan.truncatedTail = true
				pos = segEnd
				continue
			}
			pos = dataPos + esz

		case ebmlIDCluster:
			if esz < 0 {
				allClustersConcrete = false
			}
			clusterLimit := segEnd
			if esz >= 0 {
				if dataPos+esz > segEnd {
					plan.truncatedTail = true
					clusterLimit = segEnd
				} else {
					clusterLimit = dataPos + esz
				}
			}

			span := webmClusterSpan{
				payloadOffset: dataPos,
				knownSize:     esz >= 0,
			}
			var clusterTC uint64
			validEnd := dataPos
			p := dataPos
			clusterBlocks := 0

			for p < clusterLimit {
				cid, csz, cDataPos, cerr := readHeaderAt(r, p, clusterLimit)
				if cerr != nil {
					plan.truncatedTail = true
					p = segEnd
					break
				}
				if esz < 0 && isTopLevelSegmentElement(cid) {
					break
				}
				if csz < 0 || cDataPos+csz > clusterLimit {
					plan.truncatedTail = true
					p = segEnd
					break
				}

				switch cid {
				case ebmlIDClusterTimecode:
					if csz > 0 && csz <= 8 {
						var buf [8]byte
						if _, err := r.ReadAt(buf[:csz], cDataPos); err != nil {
							return nil, err
						}
						clusterTC = decodeBigEndianUint(buf[:csz])
					}

				case ebmlIDSimpleBlock:
					if csz >= 4 {
						var hdr [12]byte
						n := len(hdr)
						if csz < int64(n) {
							n = int(csz)
						}
						if _, err := r.ReadAt(hdr[:n], cDataPos); err != nil {
							return nil, err
						}
						trk, vlen, ok := decodeVintUint(hdr[:n])
						if ok && vlen+3 <= n {
							rel := int16(binary.BigEndian.Uint16(hdr[vlen : vlen+2]))
							flags := hdr[vlen+2]
							isKey := (flags & 0x80) != 0
							absTC := int64(clusterTC) + int64(rel)
							if absTC < 0 {
								absTC = 0
							}
							if trk == 0 {
								trk = 1
							}
							entry := webmCueEntry{
								absTC:           absTC,
								trackNum:        trk,
								relOffsetInData: uint64(p - dataPos),
								isKeyframe:      isKey,
							}
							if span.firstBlock == nil {
								first := entry
								span.firstBlock = &first
							}
							if isKey {
								span.cues = append(span.cues, entry)
							}
							recordBlockTimestamp(&blockCount, &prevBlockTC, &maxBlockTC, &maxBlockDur, absTC, 0)
							clusterBlocks++
						}
					}

				case ebmlIDBlockGroup:
					if csz >= 4 {
						entry, bDur, ok, gerr := inspectBlockGroupAt(r, cDataPos, csz, clusterTC, uint64(p-dataPos), plan.defaultTrack)
						if gerr != nil {
							return nil, gerr
						}
						if ok {
							if span.firstBlock == nil {
								first := entry
								span.firstBlock = &first
							}
							if entry.isKeyframe {
								span.cues = append(span.cues, entry)
							}
							recordBlockTimestamp(&blockCount, &prevBlockTC, &maxBlockTC, &maxBlockDur, entry.absTC, bDur)
							clusterBlocks++
						}
					}
				}

				p = cDataPos + csz
				validEnd = p
			}

			if validEnd > dataPos && clusterBlocks > 0 {
				span.payloadSize = validEnd - dataPos
				plan.clusters = append(plan.clusters, span)
			}

			if plan.truncatedTail {
				pos = segEnd
			} else if esz < 0 {
				pos = validEnd
			} else {
				pos = dataPos + esz
			}

		default:
			if esz < 0 || dataPos+esz > segEnd {
				plan.truncatedTail = true
				pos = segEnd
				continue
			}
			pos = dataPos + esz
		}
	}

	if !hasInfo || !hasTracks || len(plan.clusters) == 0 || blockCount == 0 {
		return nil, errNotIndexableWebM
	}

	plan.durationTicks, plan.durationMs = computeWebMDuration(plan.timecodeScale, blockCount, prevBlockTC, maxBlockTC, maxBlockDur)
	plan.alreadyIndexed = segSize >= 0 && !plan.truncatedTail && hadDuration && hadCues && allClustersConcrete
	return plan, nil
}

func recordBlockTimestamp(count *int, prevMax, curMax *int64, maxDur *uint64, absTC int64, dur uint64) {
	if *count == 0 {
		*curMax = absTC
		*prevMax = absTC
		*maxDur = dur
	} else if absTC >= *curMax {
		if absTC > *curMax {
			*prevMax = *curMax
		}
		*curMax = absTC
		*maxDur = dur
	} else if absTC > *prevMax {
		*prevMax = absTC
	}
	*count++
}

func computeWebMDuration(timecodeScale uint64, blockCount int, prevMaxTC, maxTC int64, maxBlockDur uint64) (float64, int64) {
	if timecodeScale == 0 {
		timecodeScale = defaultWebMTimecodeScale
	}
	defaultTail := int64((125 * 1_000_000) / timecodeScale)
	if defaultTail < 1 {
		defaultTail = 1
	}
	maxGap := int64((500 * 1_000_000) / timecodeScale)
	if maxGap < 1 {
		maxGap = 1
	}

	var endTicks int64
	if maxBlockDur > 0 {
		endTicks = maxTC + int64(maxBlockDur)
	} else {
		tail := defaultTail
		if blockCount >= 2 {
			if gap := maxTC - prevMaxTC; gap > 0 && gap <= maxGap {
				tail = gap
			}
		}
		endTicks = maxTC + tail
	}
	if endTicks <= 0 {
		endTicks = defaultTail
	}
	durationTicks := float64(endTicks)
	durationMs := int64(math.Round(durationTicks * float64(timecodeScale) / 1_000_000.0))
	if durationMs <= 0 {
		durationMs = 1
	}
	return durationTicks, durationMs
}

func inspectBlockGroupAt(r io.ReaderAt, offset, size int64, clusterTC, relClusterOffset, defaultTrack uint64) (webmCueEntry, uint64, bool, error) {
	end := offset + size
	p := offset
	var (
		hasBlock    bool
		hasRefBlock bool
		blockDur    uint64
		trackNum    = defaultTrack
		absTC       int64
	)
	for p < end {
		gid, gsz, gDataPos, err := readHeaderAt(r, p, end)
		if err != nil || gsz < 0 || gDataPos+gsz > end {
			return webmCueEntry{}, 0, false, nil
		}
		switch gid {
		case ebmlIDBlock:
			if gsz >= 4 {
				var hdr [12]byte
				n := len(hdr)
				if gsz < int64(n) {
					n = int(gsz)
				}
				if _, rerr := r.ReadAt(hdr[:n], gDataPos); rerr != nil {
					return webmCueEntry{}, 0, false, rerr
				}
				trk, vlen, ok := decodeVintUint(hdr[:n])
				if ok && vlen+3 <= n {
					rel := int16(binary.BigEndian.Uint16(hdr[vlen : vlen+2]))
					absTC = int64(clusterTC) + int64(rel)
					if absTC < 0 {
						absTC = 0
					}
					if trk > 0 {
						trackNum = trk
					}
					hasBlock = true
				}
			}
		case ebmlIDReferenceBlock:
			hasRefBlock = true
		case ebmlIDBlockDuration:
			if gsz > 0 && gsz <= 8 {
				var buf [8]byte
				if _, rerr := r.ReadAt(buf[:gsz], gDataPos); rerr != nil {
					return webmCueEntry{}, 0, false, rerr
				}
				blockDur = decodeBigEndianUint(buf[:gsz])
			}
		}
		p = gDataPos + gsz
	}
	if !hasBlock {
		return webmCueEntry{}, 0, false, nil
	}
	if trackNum == 0 {
		trackNum = 1
	}
	return webmCueEntry{
		absTC:           absTC,
		trackNum:        trackNum,
		relOffsetInData: relClusterOffset,
		isKeyframe:      !hasRefBlock,
	}, blockDur, true, nil
}

func parseWebMInfoPayload(raw []byte) (uint64, bool, []byte, error) {
	scale := defaultWebMTimecodeScale
	hasScale := false
	hasDuration := false
	var kept bytes.Buffer

	pos := 0
	for pos < len(raw) {
		cid, ilen, ok := decodeElementID(raw[pos:])
		if !ok {
			return 0, false, nil, errNotIndexableWebM
		}
		csz, slen, ok := decodeElementSize(raw[pos+ilen:])
		if !ok || csz < 0 || pos+ilen+slen+int(csz) > len(raw) {
			return 0, false, nil, errNotIndexableWebM
		}
		valStart := pos + ilen + slen
		valEnd := valStart + int(csz)
		val := raw[valStart:valEnd]

		switch cid {
		case ebmlIDTimecodeScale:
			if len(val) > 0 && len(val) <= 8 {
				if parsed := decodeBigEndianUint(val); parsed > 0 {
					scale = parsed
				}
			}
			hasScale = true
			kept.Write(raw[pos:valEnd])
		case ebmlIDDuration:
			if len(val) == 4 {
				f := math.Float32frombits(binary.BigEndian.Uint32(val))
				hasDuration = f > 0 && !math.IsNaN(float64(f)) && !math.IsInf(float64(f), 0)
			} else if len(val) == 8 {
				f := math.Float64frombits(binary.BigEndian.Uint64(val))
				hasDuration = f > 0 && !math.IsNaN(f) && !math.IsInf(f, 0)
			}
		case ebmlIDCRC32:
			// Strip stale Info CRC-32 since Duration is added/updated.
		default:
			kept.Write(raw[pos:valEnd])
		}
		pos = valEnd
	}

	if !hasScale {
		var pre bytes.Buffer
		pre.Write(encodeEBMLElement(ebmlIDTimecodeScale, encodeEBMLUint(scale)))
		pre.Write(kept.Bytes())
		return scale, hasDuration, pre.Bytes(), nil
	}
	return scale, hasDuration, kept.Bytes(), nil
}

func parseDefaultVideoTrack(tracksPayload []byte) uint64 {
	var fallback uint64
	pos := 0
	for pos < len(tracksPayload) {
		cid, ilen, ok := decodeElementID(tracksPayload[pos:])
		if !ok {
			break
		}
		csz, slen, ok := decodeElementSize(tracksPayload[pos+ilen:])
		if !ok || csz < 0 || pos+ilen+slen+int(csz) > len(tracksPayload) {
			break
		}
		entry := tracksPayload[pos+ilen+slen : pos+ilen+slen+int(csz)]
		if cid == ebmlIDTrackEntry {
			var num, ttype uint64
			ep := 0
			for ep < len(entry) {
				xid, xilen, xok := decodeElementID(entry[ep:])
				if !xok {
					break
				}
				xsz, xslen, xok := decodeElementSize(entry[ep+xilen:])
				if !xok || xsz < 0 || ep+xilen+xslen+int(xsz) > len(entry) {
					break
				}
				xval := entry[ep+xilen+xslen : ep+xilen+xslen+int(xsz)]
				if xid == ebmlIDTrackNumber && len(xval) > 0 && len(xval) <= 8 {
					num = decodeBigEndianUint(xval)
				} else if xid == ebmlIDTrackType && len(xval) > 0 && len(xval) <= 8 {
					ttype = decodeBigEndianUint(xval)
				}
				ep += xilen + xslen + int(xsz)
			}
			if num > 0 {
				if ttype == 1 {
					return num
				}
				if fallback == 0 {
					fallback = num
				}
			}
		}
		pos += ilen + slen + int(csz)
	}
	return fallback
}

func rewriteIndexedWebM(targetPath string, src *os.File, plan *webmContainerPlan) (int64, error) {
	var durBytes [8]byte
	binary.BigEndian.PutUint64(durBytes[:], math.Float64bits(plan.durationTicks))

	var infoBody bytes.Buffer
	infoBody.Write(plan.infoChildren)
	infoBody.Write(encodeEBMLElement(ebmlIDDuration, durBytes[:]))
	infoElem := encodeEBMLElement(ebmlIDInfo, infoBody.Bytes())

	seekHeadPlaceholder := buildWebMSeekHead(0, 0, 0)
	seekHeadLen := uint64(len(seekHeadPlaceholder))
	infoRelOffset := seekHeadLen
	tracksRelOffset := infoRelOffset + uint64(len(infoElem))
	curRelOffset := tracksRelOffset + uint64(len(plan.tracksElementBytes))

	for i := range plan.clusters {
		c := &plan.clusters[i]
		c.relSegOffset = curRelOffset
		var hdr bytes.Buffer
		hdr.Write(encodeEBMLID(ebmlIDCluster))
		hdr.Write(encodeEBMLSize(uint64(c.payloadSize)))
		c.headerBytes = hdr.Bytes()
		curRelOffset += uint64(len(c.headerBytes)) + uint64(c.payloadSize)
	}
	cuesRelOffset := curRelOffset
	cuesElem := buildWebMCuesElement(plan.clusters)
	seekHeadElem := buildWebMSeekHead(infoRelOffset, tracksRelOffset, cuesRelOffset)
	if uint64(len(seekHeadElem)) != seekHeadLen {
		return 0, fmt.Errorf("unexpected SeekHead length drift")
	}

	segmentBodySize := cuesRelOffset + uint64(len(cuesElem))
	segSizeBytes := encodeEBMLSize8(segmentBodySize)

	dir := filepath.Dir(targetPath)
	tmpFile, err := os.CreateTemp(dir, ".recording-webm-*")
	if err != nil {
		return 0, err
	}
	tmpName := tmpFile.Name()
	defer os.Remove(tmpName)

	bw := bufio.NewWriterSize(tmpFile, 128*1024)
	var written int64
	writeBytes := func(p []byte) error {
		n, werr := bw.Write(p)
		written += int64(n)
		return werr
	}

	if err := writeBytes(plan.ebmlHeaderBytes); err != nil {
		_ = tmpFile.Close()
		return 0, err
	}
	if err := writeBytes(encodeEBMLID(ebmlIDSegment)); err != nil {
		_ = tmpFile.Close()
		return 0, err
	}
	if err := writeBytes(segSizeBytes[:]); err != nil {
		_ = tmpFile.Close()
		return 0, err
	}
	if err := writeBytes(seekHeadElem); err != nil {
		_ = tmpFile.Close()
		return 0, err
	}
	if err := writeBytes(infoElem); err != nil {
		_ = tmpFile.Close()
		return 0, err
	}
	if err := writeBytes(plan.tracksElementBytes); err != nil {
		_ = tmpFile.Close()
		return 0, err
	}

	for i := range plan.clusters {
		c := &plan.clusters[i]
		if err := writeBytes(c.headerBytes); err != nil {
			_ = tmpFile.Close()
			return 0, err
		}
		section := io.NewSectionReader(src, c.payloadOffset, c.payloadSize)
		n, cerr := io.CopyN(bw, section, c.payloadSize)
		written += n
		if cerr != nil {
			_ = tmpFile.Close()
			return 0, cerr
		}
	}

	if err := writeBytes(cuesElem); err != nil {
		_ = tmpFile.Close()
		return 0, err
	}
	if err := bw.Flush(); err != nil {
		_ = tmpFile.Close()
		return 0, err
	}
	if err := tmpFile.Chmod(0600); err != nil {
		_ = tmpFile.Close()
		return 0, err
	}
	if err := tmpFile.Sync(); err != nil {
		_ = tmpFile.Close()
		return 0, err
	}
	if err := tmpFile.Close(); err != nil {
		return 0, err
	}
	if err := os.Rename(tmpName, targetPath); err != nil {
		return 0, err
	}
	return written, nil
}

func buildWebMSeekHead(infoOffset, tracksOffset, cuesOffset uint64) []byte {
	var body bytes.Buffer
	for _, item := range []struct {
		id  uint32
		pos uint64
	}{
		{ebmlIDInfo, infoOffset},
		{ebmlIDTracks, tracksOffset},
		{ebmlIDCues, cuesOffset},
	} {
		var posBytes [8]byte
		binary.BigEndian.PutUint64(posBytes[:], item.pos)
		var entry bytes.Buffer
		entry.Write(encodeEBMLElement(ebmlIDSeekID, encodeEBMLID(item.id)))
		entry.Write(encodeEBMLElement(ebmlIDSeekPosition, posBytes[:]))
		body.Write(encodeEBMLElement(ebmlIDSeek, entry.Bytes()))
	}
	return encodeEBMLElement(ebmlIDSeekHead, body.Bytes())
}

func buildWebMCuesElement(clusters []webmClusterSpan) []byte {
	var body bytes.Buffer
	lastTC := int64(-1)
	for i := range clusters {
		c := &clusters[i]
		entries := c.cues
		if len(entries) == 0 && c.firstBlock != nil {
			entries = []webmCueEntry{*c.firstBlock}
		}
		for _, cue := range entries {
			if cue.absTC == lastTC {
				continue
			}
			lastTC = cue.absTC
			var trackPos bytes.Buffer
			trackPos.Write(encodeEBMLElement(ebmlIDCueTrack, encodeEBMLUint(cue.trackNum)))
			trackPos.Write(encodeEBMLElement(ebmlIDCueClusterPos, encodeEBMLUint(c.relSegOffset)))
			if cue.relOffsetInData > 0 {
				trackPos.Write(encodeEBMLElement(ebmlIDCueRelativePos, encodeEBMLUint(cue.relOffsetInData)))
			}

			cueTC := cue.absTC
			if cueTC < 0 {
				cueTC = 0
			}
			var cuePoint bytes.Buffer
			cuePoint.Write(encodeEBMLElement(ebmlIDCueTime, encodeEBMLUint(uint64(cueTC))))
			cuePoint.Write(encodeEBMLElement(ebmlIDCueTrackPos, trackPos.Bytes()))
			body.Write(encodeEBMLElement(ebmlIDCuePoint, cuePoint.Bytes()))
		}
	}
	return encodeEBMLElement(ebmlIDCues, body.Bytes())
}

func isTopLevelSegmentElement(id uint32) bool {
	switch id {
	case ebmlIDCluster, ebmlIDCues, ebmlIDInfo, ebmlIDTracks, ebmlIDSeekHead, ebmlIDTags, ebmlIDChapters, ebmlIDAttachments, ebmlIDHeader, ebmlIDSegment:
		return true
	default:
		return false
	}
}

func readHeaderAt(r io.ReaderAt, pos, limit int64) (uint32, int64, int64, error) {
	rem := limit - pos
	if rem < 2 {
		return 0, 0, 0, io.ErrUnexpectedEOF
	}
	var hdr [12]byte
	n := len(hdr)
	if rem < int64(n) {
		n = int(rem)
	}
	if _, err := r.ReadAt(hdr[:n], pos); err != nil && !errors.Is(err, io.EOF) {
		return 0, 0, 0, err
	}
	id, ilen, ok := decodeElementID(hdr[:n])
	if !ok || ilen >= n {
		return 0, 0, 0, io.ErrUnexpectedEOF
	}
	sz, slen, ok := decodeElementSize(hdr[ilen:n])
	if !ok {
		return 0, 0, 0, io.ErrUnexpectedEOF
	}
	return id, sz, pos + int64(ilen+slen), nil
}

func decodeElementID(buf []byte) (uint32, int, bool) {
	if len(buf) == 0 || buf[0] == 0 {
		return 0, 0, false
	}
	b := buf[0]
	length := 1
	mask := byte(0x80)
	for length <= 4 && (b&mask) == 0 {
		length++
		mask >>= 1
	}
	if length > 4 || len(buf) < length {
		return 0, 0, false
	}
	val := uint32(b)
	for i := 1; i < length; i++ {
		val = (val << 8) | uint32(buf[i])
	}
	return val, length, true
}

func decodeElementSize(buf []byte) (int64, int, bool) {
	if len(buf) == 0 || buf[0] == 0 {
		return 0, 0, false
	}
	b := buf[0]
	length := 1
	mask := byte(0x80)
	for length <= 8 && (b&mask) == 0 {
		length++
		mask >>= 1
	}
	if length > 8 || len(buf) < length {
		return 0, 0, false
	}
	val := uint64(b & (mask - 1))
	for i := 1; i < length; i++ {
		val = (val << 8) | uint64(buf[i])
	}
	if val == (uint64(1)<<(7*length))-1 {
		return -1, length, true
	}
	return int64(val), length, true
}

func decodeVintUint(buf []byte) (uint64, int, bool) {
	if len(buf) == 0 || buf[0] == 0 {
		return 0, 0, false
	}
	b := buf[0]
	length := 1
	mask := byte(0x80)
	for length <= 8 && (b&mask) == 0 {
		length++
		mask >>= 1
	}
	if length > 8 || len(buf) < length {
		return 0, 0, false
	}
	val := uint64(b & (mask - 1))
	for i := 1; i < length; i++ {
		val = (val << 8) | uint64(buf[i])
	}
	return val, length, true
}

func decodeBigEndianUint(buf []byte) uint64 {
	var v uint64
	for _, b := range buf {
		v = (v << 8) | uint64(b)
	}
	return v
}

func encodeEBMLID(id uint32) []byte {
	switch {
	case id <= 0xFF:
		return []byte{byte(id)}
	case id <= 0xFFFF:
		return []byte{byte(id >> 8), byte(id)}
	case id <= 0xFFFFFF:
		return []byte{byte(id >> 16), byte(id >> 8), byte(id)}
	default:
		return []byte{byte(id >> 24), byte(id >> 16), byte(id >> 8), byte(id)}
	}
}

func encodeEBMLSize(size uint64) []byte {
	for length := 1; length <= 8; length++ {
		limit := (uint64(1) << (7 * length)) - 1
		if size < limit {
			out := make([]byte, length)
			v := size
			for i := length - 1; i >= 0; i-- {
				out[i] = byte(v)
				v >>= 8
			}
			out[0] |= byte(0x80 >> (length - 1))
			return out
		}
	}
	b := encodeEBMLSize8(size)
	return b[:]
}

func encodeEBMLSize8(size uint64) [8]byte {
	var out [8]byte
	binary.BigEndian.PutUint64(out[:], (uint64(1)<<56)|(size&0x00FFFFFFFFFFFFFF))
	return out
}

func encodeEBMLUint(v uint64) []byte {
	if v == 0 {
		return []byte{0}
	}
	var tmp [8]byte
	binary.BigEndian.PutUint64(tmp[:], v)
	i := 0
	for i < 7 && tmp[i] == 0 {
		i++
	}
	out := make([]byte, 8-i)
	copy(out, tmp[i:])
	return out
}

func encodeEBMLElement(id uint32, payload []byte) []byte {
	idBytes := encodeEBMLID(id)
	szBytes := encodeEBMLSize(uint64(len(payload)))
	out := make([]byte, 0, len(idBytes)+len(szBytes)+len(payload))
	out = append(out, idBytes...)
	out = append(out, szBytes...)
	out = append(out, payload...)
	return out
}

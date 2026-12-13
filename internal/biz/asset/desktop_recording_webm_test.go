package asset

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/ydcloud-dy/opshub/internal/conf"
)

func buildStreamingChromeWebMFixture() []byte {
	var ebmlBody bytes.Buffer
	ebmlBody.Write(encodeEBMLElement(0x4286, []byte{1}))
	ebmlBody.Write(encodeEBMLElement(0x42F7, []byte{1}))
	ebmlBody.Write(encodeEBMLElement(0x42F2, []byte{4}))
	ebmlBody.Write(encodeEBMLElement(0x42F3, []byte{8}))
	ebmlBody.Write(encodeEBMLElement(0x4282, []byte("webm")))
	ebmlBody.Write(encodeEBMLElement(0x4287, []byte{4}))
	ebmlBody.Write(encodeEBMLElement(0x4285, []byte{2}))
	ebmlHeader := encodeEBMLElement(ebmlIDHeader, ebmlBody.Bytes())

	var infoBody bytes.Buffer
	infoBody.Write(encodeEBMLElement(ebmlIDTimecodeScale, encodeEBMLUint(1_000_000)))
	infoBody.Write(encodeEBMLElement(0x4D80, []byte("Chrome")))
	infoBody.Write(encodeEBMLElement(0x5741, []byte("Chrome")))
	infoElem := encodeEBMLElement(ebmlIDInfo, infoBody.Bytes())

	var trackEntry bytes.Buffer
	trackEntry.Write(encodeEBMLElement(ebmlIDTrackNumber, []byte{1}))
	trackEntry.Write(encodeEBMLElement(0x73C5, []byte{1, 2, 3, 4, 5, 6, 7}))
	trackEntry.Write(encodeEBMLElement(ebmlIDTrackType, []byte{1}))
	trackEntry.Write(encodeEBMLElement(0x86, []byte("V_VP8")))
	tracksElem := encodeEBMLElement(ebmlIDTracks, encodeEBMLElement(ebmlIDTrackEntry, trackEntry.Bytes()))

	unknownSize := [8]byte{0x01, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF, 0xFF}

	makeBlockGroup := func(relTC int16, keyframe bool, payload []byte) []byte {
		var blk bytes.Buffer
		blk.WriteByte(0x81) // track 1
		var tc [2]byte
		binary.BigEndian.PutUint16(tc[:], uint16(relTC))
		blk.Write(tc[:])
		blk.WriteByte(0x00)
		blk.Write(payload)

		var bg bytes.Buffer
		bg.Write(encodeEBMLElement(ebmlIDBlock, blk.Bytes()))
		if !keyframe {
			bg.Write(encodeEBMLElement(ebmlIDReferenceBlock, []byte{0x00}))
		}
		return encodeEBMLElement(ebmlIDBlockGroup, bg.Bytes())
	}

	var cluster1 bytes.Buffer
	cluster1.Write(encodeEBMLID(ebmlIDCluster))
	cluster1.Write(unknownSize[:])
	cluster1.Write(encodeEBMLElement(ebmlIDClusterTimecode, encodeEBMLUint(0)))
	cluster1.Write(makeBlockGroup(0, true, []byte{0x90, 0x01, 0x02, 0x03}))
	cluster1.Write(makeBlockGroup(683, false, []byte{0x91, 0x04, 0x05}))
	cluster1.Write(makeBlockGroup(19353, true, []byte{0x90, 0x06, 0x07, 0x08}))

	var cluster2 bytes.Buffer
	cluster2.Write(encodeEBMLID(ebmlIDCluster))
	cluster2.Write(unknownSize[:])
	cluster2.Write(encodeEBMLElement(ebmlIDClusterTimecode, encodeEBMLUint(30572)))
	cluster2.Write(makeBlockGroup(0, true, []byte{0x90, 0x09, 0x0A}))
	cluster2.Write(makeBlockGroup(1134, false, []byte{0x91, 0x0B, 0x0C})) // absTC = 31706 ms

	var out bytes.Buffer
	out.Write(ebmlHeader)
	out.Write(encodeEBMLID(ebmlIDSegment))
	out.Write(unknownSize[:])
	out.Write(infoElem)
	out.Write(tracksElem)
	out.Write(cluster1.Bytes())
	out.Write(cluster2.Bytes())
	return out.Bytes()
}

func parseTestIndexedWebM(t *testing.T, data []byte) (segKnown bool, hasSeekHead bool, hasCues bool, duration float64, cueCount int) {
	t.Helper()
	id, ilen, ok := decodeElementID(data)
	if !ok || id != ebmlIDHeader {
		t.Fatalf("missing EBML header")
	}
	esz, slen, ok := decodeElementSize(data[ilen:])
	if !ok || esz <= 0 {
		t.Fatalf("invalid EBML header size")
	}
	pos := ilen + slen + int(esz)
	sid, silen, ok := decodeElementID(data[pos:])
	if !ok || sid != ebmlIDSegment {
		t.Fatalf("missing Segment")
	}
	ssz, sslen, ok := decodeElementSize(data[pos+silen:])
	if !ok {
		t.Fatalf("invalid Segment size")
	}
	segKnown = ssz >= 0
	pos += silen + sslen
	if segKnown && pos+int(ssz) != len(data) {
		t.Fatalf("Segment size=%d + start=%d != len=%d", ssz, pos, len(data))
	}
	for pos < len(data) {
		cid, cilen, ok := decodeElementID(data[pos:])
		if !ok {
			t.Fatalf("invalid child ID at %d", pos)
		}
		csz, cslen, ok := decodeElementSize(data[pos+cilen:])
		if !ok || csz < 0 {
			t.Fatalf("unknown or invalid child size=%d for 0x%X at %d", csz, cid, pos)
		}
		val := data[pos+cilen+cslen : pos+cilen+cslen+int(csz)]
		switch cid {
		case ebmlIDSeekHead:
			hasSeekHead = true
		case ebmlIDInfo:
			ip := 0
			for ip < len(val) {
				iid, iilen, _ := decodeElementID(val[ip:])
				isz, islen, _ := decodeElementSize(val[ip+iilen:])
				ival := val[ip+iilen+islen : ip+iilen+islen+int(isz)]
				if iid == ebmlIDDuration && len(ival) == 8 {
					duration = math.Float64frombits(binary.BigEndian.Uint64(ival))
				}
				ip += iilen + islen + int(isz)
			}
		case ebmlIDCues:
			hasCues = true
			cp := 0
			for cp < len(val) {
				xid, xilen, _ := decodeElementID(val[cp:])
				xsz, xslen, _ := decodeElementSize(val[cp+xilen:])
				if xid == ebmlIDCuePoint {
					cueCount++
				}
				cp += xilen + xslen + int(xsz)
			}
		}
		pos += cilen + cslen + int(csz)
	}
	return
}

func TestDesktopRecordingCompleteIndexesStreamingWebMAndSupportsIdempotentRetry(t *testing.T) {
	store := NewDesktopRecordingStore()
	path := testRecordingPath(t)
	rawWebM := buildStreamingChromeWebMFixture()
	split := len(rawWebM) / 2

	if _, err := store.Append(path, 0, bytes.NewReader(rawWebM[:split])); err != nil {
		t.Fatal(err)
	}
	appended, err := store.Append(path, 1, bytes.NewReader(rawWebM[split:]))
	if err != nil {
		t.Fatal(err)
	}
	rawUploadedBytes := appended.Bytes

	meta, err := store.Complete(path, 2, rawUploadedBytes, true)
	if err != nil {
		t.Fatalf("Complete() error = %v", err)
	}
	if !meta.Complete || !meta.Finalized {
		t.Fatalf("unexpected meta = %+v", meta)
	}

	// Idempotent retry from browser still passing rawUploadedBytes must succeed without downgrading complete.
	retried, err := store.Complete(path, 2, rawUploadedBytes, false)
	if err != nil || !retried.Complete || retried.Bytes != meta.Bytes {
		t.Fatalf("idempotent retry failed: retried=%+v err=%v", retried, err)
	}

	reloaded, err := NewDesktopRecordingStore().ReadMetadata(path)
	if err != nil || *reloaded != *meta {
		t.Fatalf("reloaded metadata mismatch: %+v vs %+v (err=%v)", reloaded, meta, err)
	}

	indexedBytes, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	segKnown, hasSeekHead, hasCues, duration, cueCount := parseTestIndexedWebM(t, indexedBytes)
	if !segKnown || !hasSeekHead || !hasCues {
		t.Fatalf("expected concrete Segment + SeekHead + Cues, got segKnown=%v seekHead=%v cues=%v", segKnown, hasSeekHead, hasCues)
	}
	if duration < 31706 || duration > 32500 {
		t.Fatalf("unexpected WebM Info.Duration = %v, want ~31831", duration)
	}
	if cueCount < 3 {
		t.Fatalf("expected >= 3 keyframe cues, got %d", cueCount)
	}
}

func TestPrepareSessionRecordingRepairsHistoricalAndAbandonedWebM(t *testing.T) {
	dir := t.TempDir()
	uc := NewDesktopSessionUseCase(nil, nil, &fakeDesktopSessionRepo{}, conf.DesktopConfig{RecordingPath: dir})

	// Case 1: Legacy finalized recording falsely marked complete=false by shutdown(false) on clean stream.
	cleanPath := filepath.Join(dir, "0bdbe2d9.webm")
	cleanRaw := buildStreamingChromeWebMFixture()
	if err := os.WriteFile(cleanPath, cleanRaw, 0600); err != nil {
		t.Fatal(err)
	}
	legacyFalseIncomplete := recordingDiskMetadata{
		RecordingMetadata: RecordingMetadata{
			Format:    "webm",
			Source:    "browser",
			Complete:  false,
			Finalized: true,
			Chunks:    2,
			Bytes:     int64(len(cleanRaw)),
			UpdatedAt: time.Now().Add(-10 * time.Minute).UTC(),
		},
		LastChunkHash:  "b1255ba749564b018ecf11926ab05e96e52b965d196ee06df9d4fdde6941cf63",
		LastChunkBytes: 40,
	}
	metaBytes, _ := json.Marshal(legacyFalseIncomplete)
	if err := os.WriteFile(cleanPath+".meta.json", metaBytes, 0600); err != nil {
		t.Fatal(err)
	}

	endedTenMinAgo := time.Now().Add(-10 * time.Minute)
	healedSession := &DesktopSession{
		ID:            75,
		SessionUUID:   "0bdbe2d9",
		Provider:      "ironrdp",
		Status:        "closed",
		CloseReason:   "user_closed",
		RecordingPath: cleanPath,
		EndedAt:       &endedTenMinAgo,
	}
	info := uc.toDesktopSessionInfo(healedSession)
	if !info.RecordingComplete {
		t.Fatalf("expected cleanly finalized legacy WebM to heal RecordingComplete=true")
	}
	healedData, err := os.ReadFile(cleanPath)
	if err != nil {
		t.Fatal(err)
	}
	segKnown, hasSeekHead, hasCues, duration, _ := parseTestIndexedWebM(t, healedData)
	if !segKnown || !hasSeekHead || !hasCues || duration < 31706 {
		t.Fatalf("healed WebM not indexed properly: segKnown=%v seekHead=%v cues=%v dur=%v", segKnown, hasSeekHead, hasCues, duration)
	}

	// Case 2: Tab-closed unfinalized recording with trailing 1-byte 0x1F Cluster start fragment.
	abandonedPath := filepath.Join(dir, "ee4f5130.webm")
	abandonedRaw := append(append([]byte(nil), cleanRaw...), 0x1F)
	if err := os.WriteFile(abandonedPath, abandonedRaw, 0600); err != nil {
		t.Fatal(err)
	}
	abandonedMeta := recordingDiskMetadata{
		RecordingMetadata: RecordingMetadata{
			Format:    "webm",
			Source:    "browser",
			Complete:  false,
			Finalized: false,
			Chunks:    4,
			Bytes:     int64(len(abandonedRaw)),
			UpdatedAt: time.Now().Add(-10 * time.Minute).UTC(),
		},
		LastChunkHash:  "347b7a3ac1c06e49ea3b43c8d37e8f1f3035aff9a4df125d5e79c633dfe4e8ff",
		LastChunkBytes: 40,
	}
	abandonedMetaBytes, _ := json.Marshal(abandonedMeta)
	if err := os.WriteFile(abandonedPath+".meta.json", abandonedMetaBytes, 0600); err != nil {
		t.Fatal(err)
	}
	abandonedSession := &DesktopSession{
		ID:            78,
		SessionUUID:   "ee4f5130",
		Provider:      "ironrdp",
		Status:        "closed",
		CloseReason:   "user_closed",
		RecordingPath: abandonedPath,
		EndedAt:       &endedTenMinAgo,
	}
	abandonedInfo := uc.toDesktopSessionInfo(abandonedSession)
	if abandonedInfo.RecordingComplete {
		t.Fatalf("abandoned unfinalized recording must remain RecordingComplete=false")
	}
	repairedAbandoned, err := os.ReadFile(abandonedPath)
	if err != nil {
		t.Fatal(err)
	}
	segKnown2, hasSeekHead2, hasCues2, duration2, _ := parseTestIndexedWebM(t, repairedAbandoned)
	if !segKnown2 || !hasSeekHead2 || !hasCues2 || duration2 < 31706 {
		t.Fatalf("abandoned WebM not trimmed/indexed properly: segKnown=%v seekHead=%v cues=%v dur=%v", segKnown2, hasSeekHead2, hasCues2, duration2)
	}

	// Case 3: Already-indexed CLEAN_EOF tab-close recording covering full session duration (session 81 pattern).
	session81Path := filepath.Join(dir, "3318df8a.webm")
	if err := os.WriteFile(session81Path, healedData, 0600); err != nil {
		t.Fatal(err)
	}
	s81Started := endedTenMinAgo.Add(-33 * time.Second)
	s81Meta := recordingDiskMetadata{
		RecordingMetadata: RecordingMetadata{
			Format:    "webm",
			Source:    "browser",
			Complete:  false,
			Finalized: true,
			Chunks:    21,
			Bytes:     int64(len(healedData)),
			UpdatedAt: time.Now().Add(-5 * time.Minute).UTC(),
		},
		LastChunkHash:    "7c816dfe1a196a2d6648e245296ef3028cff37f980f0fb179960aefcac82fb73",
		LastChunkBytes:   40,
		UploadedBytes:    int64(len(cleanRaw)),
		Indexed:          true,
		DurationMs:       31831,
		HadTruncatedTail: false,
	}
	s81MetaBytes, _ := json.Marshal(s81Meta)
	if err := os.WriteFile(session81Path+".meta.json", s81MetaBytes, 0600); err != nil {
		t.Fatal(err)
	}
	s81Info := uc.toDesktopSessionInfo(&DesktopSession{
		ID:            81,
		SessionUUID:   "3318df8a",
		Provider:      "ironrdp",
		Status:        "closed",
		CloseReason:   "connection_closed",
		RecordingPath: session81Path,
		StartedAt:     &s81Started,
		EndedAt:       &endedTenMinAgo,
	})
	if !s81Info.RecordingComplete {
		t.Fatalf("expected full-duration CLEAN_EOF tab-close recording to reconcile RecordingComplete=true")
	}
}

func TestAppendAndCompleteRecordingFinalizesInSinglePostCloseRequest(t *testing.T) {
	dir := t.TempDir()
	recordingFile := filepath.Join(dir, "atomic-pagehide.webm")
	started := time.Now().Add(-35 * time.Second)
	ended := time.Now().Add(-50 * time.Millisecond)
	session := &DesktopSession{
		ID:            82,
		SessionUUID:   "atomic-pagehide",
		UserID:        1,
		Provider:      "ironrdp",
		Status:        "closed",
		CloseReason:   "connection_closed",
		RecordingPath: recordingFile,
		StartedAt:     &started,
		EndedAt:       &ended,
	}
	repo := &fakeDesktopSessionRepo{sessions: map[uint]*DesktopSession{82: session}}
	uc := NewDesktopSessionUseCase(nil, nil, repo, conf.DesktopConfig{RecordingPath: dir})

	rawWebM := buildStreamingChromeWebMFixture()
	split := len(rawWebM) / 2
	if _, err := uc.AppendRecording(context.Background(), 82, 1, 0, bytes.NewReader(rawWebM[:split])); err != nil {
		t.Fatalf("AppendRecording(0) error = %v", err)
	}
	meta, err := uc.AppendAndCompleteRecording(context.Background(), 82, 1, 1, bytes.NewReader(rawWebM[split:]), true)
	if err != nil {
		t.Fatalf("AppendAndCompleteRecording(1) error = %v", err)
	}
	if !meta.Complete || !meta.Finalized || meta.Chunks != 2 {
		t.Fatalf("unexpected final metadata = %+v", meta)
	}
	info := uc.toDesktopSessionInfo(session)
	if !info.RecordingComplete {
		t.Fatalf("expected immediate RecordingComplete=true right after tab close without waiting 2m grace")
	}
	data, err := os.ReadFile(recordingFile)
	if err != nil {
		t.Fatal(err)
	}
	segKnown, hasSeekHead, hasCues, duration, _ := parseTestIndexedWebM(t, data)
	if !segKnown || !hasSeekHead || !hasCues || duration < 31706 {
		t.Fatalf("atomic finalized WebM not indexed: segKnown=%v seekHead=%v cues=%v dur=%v", segKnown, hasSeekHead, hasCues, duration)
	}
}

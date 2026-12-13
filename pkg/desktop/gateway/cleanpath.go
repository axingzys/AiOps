package gateway

import (
	"crypto/subtle"
	"encoding/asn1"
	"unicode/utf8"
)

// MaxCleanPathRequestBytes bounds the initial authentication message, before the
// proxy switches to ordinary RDP traffic. The SDK sends one complete DER PDU.
const MaxCleanPathRequestBytes = 64 * 1024

// ValidateCleanPathRequest binds the browser's initial RDCleanPath request to
// the platform session whose single-use WebSocket ticket was consumed. Gateway
// authenticates the JWT itself; this comparison prevents a valid token for a
// different session from being substituted into this session's tunnel.
//
// The ASN.1 EXPLICIT context tags follow IronRDP's RDCleanPathPdu:
// https://github.com/Devolutions/IronRDP/blob/master/crates/ironrdp-rdcleanpath/src/lib.rs
// Only an ordinary client request is accepted, not responses or VMConnect.
// Errors deliberately contain no received or expected authentication material.
func ValidateCleanPathRequest(frame []byte, expectedToken, expectedDestination string) error {
	if len(frame) == 0 || len(frame) > MaxCleanPathRequestBytes || expectedToken == "" || expectedDestination == "" {
		return ErrInvalidRequest
	}
	var sequence asn1.RawValue
	rest, err := asn1.Unmarshal(frame, &sequence)
	if err != nil || len(rest) != 0 || sequence.Class != asn1.ClassUniversal || sequence.Tag != asn1.TagSequence || !sequence.IsCompound {
		return ErrInvalidRequest
	}
	fields := sequence.Bytes
	previousTag := -1
	var seenVersion, seenDestination, seenToken, seenX224 bool
	for len(fields) != 0 {
		var field asn1.RawValue
		fields, err = asn1.Unmarshal(fields, &field)
		if err != nil || field.Class != asn1.ClassContextSpecific || !field.IsCompound || field.Tag <= previousTag {
			return ErrInvalidRequest
		}
		previousTag = field.Tag
		var value asn1.RawValue
		extra, err := asn1.Unmarshal(field.Bytes, &value)
		if err != nil || len(extra) != 0 || value.Class != asn1.ClassUniversal || value.IsCompound {
			return ErrInvalidRequest
		}
		switch field.Tag {
		case 0:
			var version int
			if _, err := asn1.Unmarshal(field.Bytes, &version); err != nil || version != 3390 {
				return ErrInvalidRequest
			}
			seenVersion = true
		case 2, 3, 4, 5:
			if value.Tag != asn1.TagUTF8String || !utf8.Valid(value.Bytes) {
				return ErrInvalidRequest
			}
			switch field.Tag {
			case 2:
				if string(value.Bytes) != expectedDestination {
					return ErrInvalidRequest
				}
				seenDestination = true
			case 3:
				if subtle.ConstantTimeCompare(value.Bytes, []byte(expectedToken)) != 1 {
					return ErrInvalidRequest
				}
				seenToken = true
			}
		case 6:
			if value.Tag != asn1.TagOctetString || len(value.Bytes) == 0 {
				return ErrInvalidRequest
			}
			seenX224 = true
		default:
			return ErrInvalidRequest
		}
	}
	if !seenVersion || !seenDestination || !seenToken || !seenX224 {
		return ErrInvalidRequest
	}
	return nil
}

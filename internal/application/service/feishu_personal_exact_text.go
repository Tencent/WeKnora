package service

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf16"
	"unicode/utf8"
)

const exactPersonalTextVersion = "exact-text-utf8-utf16-v1"

// TXT has no external dependency graph. Decode only explicit Unicode formats;
// binary/Office disguised as TXT still passes the existing officeguard first.
func decodeExactPersonalText(data []byte) (string, error) {
	if bytes.HasPrefix(data, []byte{0xef, 0xbb, 0xbf}) {
		data = data[3:]
	}
	var text string
	if bytes.HasPrefix(data, []byte{0xff, 0xfe}) || bytes.HasPrefix(data, []byte{0xfe, 0xff}) {
		var order binary.ByteOrder = binary.LittleEndian
		if data[0] == 0xfe {
			order = binary.BigEndian
		}
		data = data[2:]
		if len(data)%2 != 0 {
			return "", errors.New("invalid_txt_encoding")
		}
		units := make([]uint16, len(data)/2)
		for i := range units {
			units[i] = order.Uint16(data[i*2:])
		}
		for i := 0; i < len(units); i++ {
			u := units[i]
			if u >= 0xd800 && u <= 0xdbff {
				if i+1 == len(units) || units[i+1] < 0xdc00 || units[i+1] > 0xdfff {
					return "", errors.New("invalid_txt_encoding")
				}
				i++
			} else if u >= 0xdc00 && u <= 0xdfff {
				return "", errors.New("invalid_txt_encoding")
			}
		}
		text = string(utf16.Decode(units))
	} else {
		if !utf8.Valid(data) {
			return "", errors.New("invalid_txt_encoding")
		}
		text = string(data)
	}
	for _, r := range text {
		if r < 32 && r != '\t' && r != '\r' && r != '\n' && r != '\f' {
			return "", errors.New("binary_txt_content")
		}
	}
	if strings.TrimSpace(text) == "" {
		return "", errors.New("empty_txt_content")
	}
	return text, nil
}

func (p *PersonalRecovery) parseExactPersonalText(
	ctx context.Context, source *personalExactDocument,
) (*personalExactParsedDocument, error) {
	text, err := decodeExactPersonalText(source.file)
	if err != nil {
		return nil, err
	}
	textHash := sha256.Sum256([]byte(text))
	canonical, err := json.Marshal([]string{
		source.fileSHA256, hex.EncodeToString(textHash[:]), exactPersonalTextVersion,
	})
	if err != nil {
		return nil, err
	}
	if _, err = p.revalidateExactPersonalDocument(ctx, source); err != nil {
		return nil, err
	}
	digest := sha256.Sum256(canonical)
	return &personalExactParsedDocument{
		source: source, markdown: text, parserVersion: exactPersonalTextVersion,
		outputSHA256: hex.EncodeToString(digest[:]),
	}, nil
}

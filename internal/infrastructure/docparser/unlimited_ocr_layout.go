package docparser

import (
	"bytes"
	"fmt"
	"image"
	"image/draw"
	"image/png"
	"regexp"
	"strconv"
	"strings"

	"github.com/Tencent/WeKnora/internal/types"
)

// The upstream format is documented in baidu/Unlimited-OCR/utils/README.md.
// This initial adapter accepts complete, independent blocks on ONE image only.
var unlimitedOCRBlockHeader = regexp.MustCompile(
	`(?s)^\s*([a-z_]+)\s*(?:<LEVEL([1-6])>)?\s*` +
		`\[\s*(\d{1,4})\s*,\s*(\d{1,4})\s*,\s*(\d{1,4})\s*,\s*(\d{1,4})\s*\]\s*` +
		`(?:<LEVEL([1-6])>)?\s*<FORK>(.*)$`)

// This is the narrow cleanup subset of upstream STRAY_TOKEN_RE that does
// not erase opening block headers before the strict parser can validate them.
var unlimitedOCRResidualTokens = regexp.MustCompile(
	`(?i)<[|｜]/?[a-zA-Z_]+[|｜]>|<image>|<\s*/\s*(?:BLOCK|FORK|LEVEL\s*\d*|MERGE)\s*>`)

var unlimitedOCRUnparsedControl = regexp.MustCompile(
	`(?i)<\s*/?\s*(?:PAGE\s*\d*|BLOCK|FORK|LEVEL\s*\d*|MERGE)\s*>`)

func unlimitedOCRLayout(raw string, source image.Image) (string, []types.ImageRef, error) {
	raw = strings.TrimSpace(raw)
	if !strings.HasPrefix(raw, "<PAGE>") || strings.Count(raw, "<PAGE>") != 1 || strings.Contains(raw, "<MERGE>") {
		return "", nil, fmt.Errorf("unlimited OCR requires one complete page of independent layout blocks")
	}
	segments := strings.Split(strings.TrimPrefix(raw, "<PAGE>"), "<BLOCK>")
	if len(segments) < 2 || len(segments) > 201 || strings.TrimSpace(segments[0]) != "" {
		return "", nil, fmt.Errorf("unlimited OCR returned an unsupported or empty layout")
	}
	var markdown []string
	var images []types.ImageRef
	var budget unlimitedOCRCropBudget
	for _, segment := range segments[1:] {
		match := unlimitedOCRBlockHeader.FindStringSubmatch(segment)
		if match == nil {
			return "", nil, fmt.Errorf("unlimited OCR returned a malformed layout block")
		}
		if match[2] != "" && match[7] != "" {
			return "", nil, fmt.Errorf("unlimited OCR returned ambiguous heading levels")
		}
		var box [4]int
		for i := range box {
			box[i], _ = strconv.Atoi(match[i+3])
			if box[i] > 1000 {
				return "", nil, fmt.Errorf("unlimited OCR layout coordinates are out of range")
			}
		}
		if box[0] > box[2] || box[1] > box[3] {
			return "", nil, fmt.Errorf("unlimited OCR layout coordinates are inverted")
		}
		text := strings.TrimSpace(unlimitedOCRResidualTokens.ReplaceAllString(match[8], ""))
		if unlimitedOCRUnparsedControl.MatchString(text) || strings.Contains(text, "<LEVEL") ||
			strings.Contains(text, "<PAGE") || strings.Contains(text, "</PAGE") {
			return "", nil, fmt.Errorf("unlimited OCR returned incomplete layout control tokens")
		}
		switch match[1] {
		case "title":
			if text == "" {
				return "", nil, fmt.Errorf("unlimited OCR returned an empty title")
			}
			level := firstNonEmpty(match[2], match[7], "1")
			n, _ := strconv.Atoi(level)
			markdown = append(markdown, strings.Repeat("#", n)+" "+text)
		case "image", "figure", "picture", "chart", "seal", "img":
			if len(images) >= types.MaxInlineDocumentImages-1 {
				return "", nil, fmt.Errorf("unlimited OCR result exceeds the image budget")
			}
			ref, err := unlimitedOCRCrop(source, box, len(images)+1, &budget)
			if err != nil {
				return "", nil, err
			}
			images = append(images, ref)
			markdown = append(markdown, "![]("+ref.OriginalRef+")")
			if text != "" && text != "[image]" && text != "[figure]" && text != "[non-text]" {
				markdown = append(markdown, text)
			}
		case "text", "table", "equation", "header", "footer", "page_number", "image_caption",
			"image_footnote", "page_footnote", "ref_text", "aside_text", "algorithm":
			if text == "" {
				return "", nil, fmt.Errorf("unlimited OCR returned an empty content block")
			}
			if match[1] == "table" && (!strings.HasPrefix(text, "<table") || !strings.HasSuffix(text, "</table>")) {
				return "", nil, fmt.Errorf("unlimited OCR returned an incomplete HTML table")
			}
			markdown = append(markdown, text)
		default:
			return "", nil, fmt.Errorf("unlimited OCR returned an unsupported layout block type")
		}
	}
	return strings.Join(markdown, "\n\n"), images, nil
}

type unlimitedOCRCropBudget struct {
	pixels uint64
	bytes  int
}

func unlimitedOCRCrop(
	source image.Image, box [4]int, index int, budget *unlimitedOCRCropBudget,
) (types.ImageRef, error) {
	bounds := source.Bounds()
	x := func(value int) int { return bounds.Min.X + int(int64(value)*int64(bounds.Dx())/1000) }
	y := func(value int) int { return bounds.Min.Y + int(int64(value)*int64(bounds.Dy())/1000) }
	rect := image.Rect(x(box[0]), y(box[1]), x(box[2]), y(box[3])).Intersect(bounds)
	if rect.Empty() {
		return types.ImageRef{}, fmt.Errorf("unlimited OCR returned an empty image region")
	}
	pixels := uint64(rect.Dx()) * uint64(rect.Dy())
	if pixels > maxInlineImagePixels-budget.pixels {
		return types.ImageRef{}, fmt.Errorf("unlimited OCR crops exceed the total pixel budget")
	}
	budget.pixels += pixels
	crop := image.NewRGBA(image.Rect(0, 0, rect.Dx(), rect.Dy()))
	draw.Draw(crop, crop.Bounds(), source, rect.Min, draw.Src)
	var data bytes.Buffer
	if err := png.Encode(&data, crop); err != nil {
		return types.ImageRef{}, fmt.Errorf("encode unlimited OCR image crop")
	}
	if data.Len() > maxRemoteImageSize-budget.bytes {
		return types.ImageRef{}, fmt.Errorf("unlimited OCR crops exceed the total encoded-image budget")
	}
	budget.bytes += data.Len()
	name := fmt.Sprintf("unlimited-ocr-figure-%d.png", index)
	return types.ImageRef{Filename: name, OriginalRef: name, MimeType: "image/png", ImageData: data.Bytes()}, nil
}

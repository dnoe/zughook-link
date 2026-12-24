package e2e

import (
	"bytes"
	"compress/zlib"
	"encoding/xml"
	"fmt"
	"io"
	"regexp"
	"strings"
)

// PDFA3Report summarizes structural PDF/A-3 and ZUGFeRD/Factur-X markers
// extracted from a hybrid PDF binary using pure Go standard library packages.
type PDFA3Report struct {
	ByteLen           int
	XMPPresent        bool
	PDFAPart3         bool
	PDFAConformance   string
	HasFacturXXMPName bool
	HasConformanceXMP bool
	EmbeddedXML       string
	EmbeddedXMLValid  bool
}

var (
	rePartElem      = regexp.MustCompile(`pdfaid:part>\s*([0-9]+)\s*<`)
	rePartAttr      = regexp.MustCompile(`pdfaid:part="([0-9]+)"`)
	reConfElem      = regexp.MustCompile(`pdfaid:conformance>\s*([A-Za-z]+)\s*<`)
	reConfAttr      = regexp.MustCompile(`pdfaid:conformance="([A-Za-z]+)"`)
	reStreamKeyword = regexp.MustCompile(`stream(?:\r\n|\n)`)
)

// InspectPDFA3 verifies PDF/A-3 headers, XMP identification/Factur-X metadata,
// and locates the embedded CII `factur-x.xml` attachment inside PDF streams
// (checking both raw and FlateDecode zlib-compressed streams).
func InspectPDFA3(pdfBytes []byte) (*PDFA3Report, error) {
	if !bytes.HasPrefix(pdfBytes, []byte("%PDF-1.")) && !bytes.HasPrefix(pdfBytes, []byte("%PDF-2.")) {
		return nil, fmt.Errorf("not a valid PDF binary (missing %%PDF- header)")
	}
	tailStart := len(pdfBytes) - 2048
	if tailStart < 0 {
		tailStart = 0
	}
	if !bytes.Contains(pdfBytes[tailStart:], []byte("%%EOF")) {
		return nil, fmt.Errorf("PDF binary missing %%%%EOF trailer")
	}

	rep := &PDFA3Report{
		ByteLen: len(pdfBytes),
	}

	// Inspect XMP packet from raw PDF bytes or decompressed streams.
	candidates := [][]byte{pdfBytes}
	for _, streamData := range extractStreams(pdfBytes) {
		candidates = append(candidates, streamData)
	}

	var xmpPacket string
	for _, chunk := range candidates {
		if xmpPacket == "" {
			if p := extractXMP(chunk); p != "" {
				xmpPacket = p
			}
		}
		if rep.EmbeddedXML == "" {
			if x := extractCIIXML(chunk); x != "" {
				rep.EmbeddedXML = x
			}
		}
	}

	if xmpPacket == "" {
		return rep, fmt.Errorf("PDF/A-3 XMP metadata packet not found")
	}
	rep.XMPPresent = true
	if m := rePartElem.FindStringSubmatch(xmpPacket); len(m) == 2 && m[1] == "3" {
		rep.PDFAPart3 = true
	} else if m := rePartAttr.FindStringSubmatch(xmpPacket); len(m) == 2 && m[1] == "3" {
		rep.PDFAPart3 = true
	}
	if m := reConfElem.FindStringSubmatch(xmpPacket); len(m) == 2 {
		rep.PDFAConformance = strings.ToUpper(m[1])
	} else if m := reConfAttr.FindStringSubmatch(xmpPacket); len(m) == 2 {
		rep.PDFAConformance = strings.ToUpper(m[1])
	}
	rep.HasFacturXXMPName = strings.Contains(xmpPacket, "factur-x.xml")
	rep.HasConformanceXMP = strings.Contains(xmpPacket, "EN 16931")

	if !rep.PDFAPart3 {
		return rep, fmt.Errorf("XMP missing pdfaid:part=3")
	}
	if rep.PDFAConformance != "A" && rep.PDFAConformance != "B" && rep.PDFAConformance != "U" {
		return rep, fmt.Errorf("unexpected pdfaid:conformance %q (want A, B, or U)", rep.PDFAConformance)
	}
	if !rep.HasFacturXXMPName || !rep.HasConformanceXMP {
		return rep, fmt.Errorf("XMP missing Factur-X DocumentFileName or EN 16931 ConformanceLevel")
	}
	if rep.EmbeddedXML == "" {
		return rep, fmt.Errorf("embedded CrossIndustryInvoice XML not found in PDF streams")
	}

	var v any
	if err := xml.Unmarshal([]byte(rep.EmbeddedXML), &v); err != nil {
		return rep, fmt.Errorf("embedded XML is malformed: %w", err)
	}
	rep.EmbeddedXMLValid = true
	return rep, nil
}

func extractStreams(pdfBytes []byte) [][]byte {
	var out [][]byte
	offset := 0
	for offset < len(pdfBytes) {
		loc := reStreamKeyword.FindIndex(pdfBytes[offset:])
		if loc == nil {
			break
		}
		dataStart := offset + loc[1]
		endIdx := bytes.Index(pdfBytes[dataStart:], []byte("endstream"))
		if endIdx < 0 {
			break
		}
		rawStream := pdfBytes[dataStart : dataStart+endIdx]
		rawStream = bytes.TrimRight(rawStream, "\r\n")
		out = append(out, rawStream)

		if zr, err := zlib.NewReader(bytes.NewReader(rawStream)); err == nil {
			if dec, readErr := io.ReadAll(io.LimitReader(zr, 8<<20)); readErr == nil && len(dec) > 0 {
				out = append(out, dec)
			}
			zr.Close()
		}
		offset = dataStart + endIdx + len("endstream")
	}
	return out
}

func extractXMP(data []byte) string {
	start := bytes.Index(data, []byte("<?xpacket"))
	if start < 0 {
		return ""
	}
	endMarker := bytes.Index(data[start:], []byte("<?xpacket end"))
	if endMarker < 0 {
		return ""
	}
	closeBracket := bytes.IndexByte(data[start+endMarker:], '>')
	if closeBracket < 0 {
		return ""
	}
	return string(data[start : start+endMarker+closeBracket+1])
}

func extractCIIXML(data []byte) string {
	rootIdx := bytes.Index(data, []byte("<rsm:CrossIndustryInvoice"))
	if rootIdx < 0 {
		return ""
	}
	start := rootIdx
	if xmlDecl := bytes.LastIndex(data[:rootIdx], []byte("<?xml")); xmlDecl >= 0 && rootIdx-xmlDecl < 256 {
		start = xmlDecl
	}
	closeTag := []byte("</rsm:CrossIndustryInvoice>")
	endIdx := bytes.Index(data[rootIdx:], closeTag)
	if endIdx < 0 {
		return ""
	}
	return string(data[start : rootIdx+endIdx+len(closeTag)])
}

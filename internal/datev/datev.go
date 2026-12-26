// Package datev generates offline zero-float DATEV EXTF v700 Buchungsstapel CSV
// and DATEV XML-Schnittstelle online v6.0 (document.xml + ledger.xml) directly from Stripe invoice JSON.
package datev

import (
	"bytes"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"strconv"
	"strings"
	"time"
)

const (
	ChartSKR03 = "SKR03"
	ChartSKR04 = "SKR04"
)

// Options configures offline DATEV export parameters.
type Options struct {
	Chart            string // "SKR03" (default) or "SKR04"
	ConsultantNo     string // Beraternummer (default "10001")
	ClientNo         string // Mandantennummer (default "20001")
	DebtorAccount    string // Counter account (default "10000" outbound / "70000" inbound)
	Direction        string // "outbound" (default) or "inbound"
	DocumentFilename string
}

// ExportResult holds in-memory DATEV EXTF CSV and XML-Schnittstelle online artifacts.
type ExportResult struct {
	Mode          string `json:"mode,omitempty"`
	Chart         string `json:"chart"`
	Direction     string `json:"direction"`
	CSVFilename   string `json:"csv_filename"`
	CSV           string `json:"csv"`
	DocumentXML   string `json:"document_xml"`
	LedgerXML     string `json:"ledger_xml"`
	RowCount      int    `json:"row_count"`
	InvoiceNumber string `json:"invoice_number"`
	Currency      string `json:"currency"`
	GrandTotal    string `json:"grand_total"`
}

type stripeInvoice struct {
	ID              string            `json:"id"`
	Number          string            `json:"number"`
	Currency        string            `json:"currency"`
	Created         int64             `json:"created"`
	DueDate         int64             `json:"due_date"`
	Subtotal        int64             `json:"subtotal"`
	Tax             int64             `json:"tax"`
	Total           int64             `json:"total"`
	CustomerName    string            `json:"customer_name"`
	CustomerTaxIDs  []stripeTaxID     `json:"customer_tax_ids"`
	TotalTaxAmounts []stripeTaxAmount `json:"total_tax_amounts"`
	Metadata        map[string]string `json:"metadata"`
}

type stripeTaxID struct {
	Type  string `json:"type"`
	Value string `json:"value"`
}

type stripeTaxAmount struct {
	Amount        int64           `json:"amount"`
	TaxableAmount *int64          `json:"taxable_amount"`
	TaxRate       json.RawMessage `json:"tax_rate"`
}

type exportRow struct {
	Category  string
	RateBps   int64
	Gross     int64
	AccountNo string
	BUCode    string
}

func isDigitsASCII(s string) bool {
	if len(s) == 0 || len(s) > 12 {
		return false
	}
	for i := 0; i < len(s); i++ {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func isValidCurrencyISO(s string) bool {
	if len(s) != 3 {
		return false
	}
	for i := 0; i < 3; i++ {
		if s[i] < 'A' || s[i] > 'Z' {
			return false
		}
	}
	return true
}

func sanitizeFilenameToken(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "export"
	}
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		c := s[i]
		if (c >= 'A' && c <= 'Z') || (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '.' || c == '_' || c == '-' {
			b.WriteByte(c)
		} else if c == '/' || c == '\\' || c == ' ' {
			b.WriteByte('-')
		} else {
			b.WriteByte('_')
		}
		if b.Len() >= 80 {
			break
		}
	}
	out := strings.TrimLeft(b.String(), ".-")
	if out == "" {
		return "export"
	}
	return out
}

func normalizeOpts(opts Options) (Options, error) {
	c := strings.ToUpper(strings.TrimSpace(opts.Chart))
	if c != ChartSKR04 {
		c = ChartSKR03
	}
	opts.Chart = c
	dir := strings.ToLower(strings.TrimSpace(opts.Direction))
	if dir != "inbound" {
		dir = "outbound"
	}
	opts.Direction = dir
	if strings.ContainsAny(opts.ConsultantNo, "\r\n") {
		return opts, fmt.Errorf("invalid consultant_no: control characters not allowed")
	}
	opts.ConsultantNo = strings.TrimSpace(opts.ConsultantNo)
	if opts.ConsultantNo == "" {
		opts.ConsultantNo = "10001"
	} else if !isDigitsASCII(opts.ConsultantNo) {
		return opts, fmt.Errorf("invalid consultant_no: must be 1-12 ASCII digits")
	}
	if strings.ContainsAny(opts.ClientNo, "\r\n") {
		return opts, fmt.Errorf("invalid client_no: control characters not allowed")
	}
	opts.ClientNo = strings.TrimSpace(opts.ClientNo)
	if opts.ClientNo == "" {
		opts.ClientNo = "20001"
	} else if !isDigitsASCII(opts.ClientNo) {
		return opts, fmt.Errorf("invalid client_no: must be 1-12 ASCII digits")
	}
	if strings.ContainsAny(opts.DebtorAccount, "\r\n") {
		return opts, fmt.Errorf("invalid debtor_account: control characters not allowed")
	}
	opts.DebtorAccount = strings.TrimSpace(opts.DebtorAccount)
	if opts.DebtorAccount == "" {
		if opts.Direction == "inbound" {
			opts.DebtorAccount = "70000"
		} else {
			opts.DebtorAccount = "10000"
		}
	} else if !isDigitsASCII(opts.DebtorAccount) {
		return opts, fmt.Errorf("invalid debtor_account: must be 1-12 ASCII digits")
	}
	if strings.TrimSpace(opts.DocumentFilename) == "" {
		opts.DocumentFilename = "invoice.xml"
	}
	return opts, nil
}

func neutralizeCSVField(s string) string {
	s = strings.ReplaceAll(s, "\r", " ")
	s = strings.ReplaceAll(s, "\n", " ")
	s = strings.TrimSpace(s)
	if len(s) > 0 {
		switch s[0] {
		case '=', '+', '-', '@', '\t':
			s = "'" + s
		}
	}
	return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
}

func xmlEsc(s string) string {
	var buf bytes.Buffer
	_ = xml.EscapeText(&buf, []byte(strings.TrimSpace(s)))
	return buf.String()
}

func formatGermanDecimal(minor int64, exp int) string {
	neg := minor < 0
	if neg {
		minor = -minor
	}
	scale := int64(1)
	for i := 0; i < exp; i++ {
		scale *= 10
	}
	whole := minor / scale
	frac := minor % scale
	var out string
	if exp == 0 {
		out = strconv.FormatInt(whole, 10)
	} else {
		out = fmt.Sprintf("%d,%0"+strconv.Itoa(exp)+"d", whole, frac)
	}
	if neg {
		return "-" + out
	}
	return out
}

func formatISODecimal(minor int64, exp int) string {
	return strings.ReplaceAll(formatGermanDecimal(minor, exp), ",", ".")
}

func formatBps(bps int64) string {
	whole := bps / 100
	frac := bps % 100
	if frac < 0 {
		frac = -frac
	}
	if frac == 0 {
		return strconv.FormatInt(whole, 10)
	}
	return fmt.Sprintf("%d.%02d", whole, frac)
}

func parsePercentBps(raw json.RawMessage) int64 {
	if len(raw) == 0 {
		return 0
	}
	var obj struct {
		Percentage json.Number `json:"percentage"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	if err := dec.Decode(&obj); err != nil {
		return 0
	}
	s := strings.TrimSpace(obj.Percentage.String())
	if s == "" {
		return 0
	}
	neg := strings.HasPrefix(s, "-")
	if neg {
		s = s[1:]
	}
	wholeStr, fracStr, _ := strings.Cut(s, ".")
	whole, err := strconv.ParseInt(wholeStr, 10, 64)
	if err != nil {
		return 0
	}
	if len(fracStr) > 2 {
		fracStr = fracStr[:2]
	}
	for len(fracStr) < 2 {
		fracStr += "0"
	}
	frac, _ := strconv.ParseInt(fracStr, 10, 64)
	bps := whole*100 + frac
	if neg {
		bps = -bps
	}
	return bps
}

func kontoForTax(chart, direction, cat string, bps int64) (konto, buCode string) {
	if direction == "inbound" {
		if chart == ChartSKR04 {
			switch cat {
			case "AE", "K":
				return "5925", "94"
			case "E", "G", "O", "Z":
				return "6300", ""
			default:
				if bps == 700 {
					return "5300", "8"
				}
				return "5400", "9"
			}
		}
		switch cat {
		case "AE", "K":
			return "3125", "94"
		case "E", "G", "O", "Z":
			return "4980", ""
		default:
			if bps == 700 {
				return "3300", "8"
			}
			return "3400", "9"
		}
	}
	if chart == ChartSKR04 {
		switch cat {
		case "AE", "K":
			return "4125", ""
		case "G":
			return "4120", ""
		case "E", "O", "Z":
			return "4100", ""
		default:
			if bps == 700 {
				return "4300", "2"
			}
			if bps == 0 {
				return "4100", ""
			}
			return "4400", "3"
		}
	}
	switch cat {
	case "AE", "K":
		return "8125", ""
	case "G":
		return "8120", ""
	case "E", "O", "Z":
		return "8100", ""
	default:
		if bps == 700 {
			return "8300", "2"
		}
		if bps == 0 {
			return "8100", ""
		}
		return "8400", "3"
	}
}

// ExportStripeJSON converts a Stripe invoice JSON payload into DATEV EXTF CSV + online XML v6.0
// completely offline in memory with zero disk writes or network calls.
func ExportStripeJSON(raw []byte, opts Options) (*ExportResult, error) {
	opts, err := normalizeOpts(opts)
	if err != nil {
		return nil, err
	}
	var inv stripeInvoice
	if err := json.Unmarshal(raw, &inv); err != nil {
		return nil, fmt.Errorf("invalid stripe invoice JSON: %w", err)
	}
	cur := strings.ToUpper(strings.TrimSpace(inv.Currency))
	if !isValidCurrencyISO(cur) {
		return nil, fmt.Errorf("invalid currency %q: must be 3-letter ISO-4217 code", inv.Currency)
	}
	invNum := strings.TrimSpace(inv.Number)
	if invNum == "" {
		invNum = strings.TrimSpace(inv.ID)
	}
	if invNum == "" {
		invNum = "INV-1"
	}
	issueTime := time.Now().UTC()
	if inv.Created > 0 {
		issueTime = time.Unix(inv.Created, 0).UTC()
	}
	issueDateISO := issueTime.Format("2006-01-02")
	dueDateISO := ""
	if inv.DueDate > 0 {
		dueDateISO = time.Unix(inv.DueDate, 0).UTC().Format("2006-01-02")
	}

	partyVAT := ""
	for _, tid := range inv.CustomerTaxIDs {
		if v := strings.TrimSpace(tid.Value); v != "" {
			partyVAT = v
			break
		}
	}
	metaCat := strings.ToUpper(strings.TrimSpace(inv.Metadata["zh_tax_category"]))

	var rows []exportRow
	for _, ta := range inv.TotalTaxAmounts {
		bps := parsePercentBps(ta.TaxRate)
		basis := inv.Subtotal
		if ta.TaxableAmount != nil {
			basis = *ta.TaxableAmount
		}
		if bps == 0 && basis > 0 && ta.Amount > 0 {
			bps = (ta.Amount*10000 + basis/2) / basis
		}
		cat := "S"
		if bps == 0 {
			if metaCat != "" {
				cat = metaCat
			} else {
				cat = "E"
			}
		}
		acct, bu := kontoForTax(opts.Chart, opts.Direction, cat, bps)
		rows = append(rows, exportRow{
			Category:  cat,
			RateBps:   bps,
			Gross:     basis + ta.Amount,
			AccountNo: acct,
			BUCode:    bu,
		})
	}
	if len(rows) == 0 {
		cat := "S"
		var bps int64
		if inv.Subtotal > 0 && inv.Tax > 0 {
			bps = (inv.Tax*10000 + inv.Subtotal/2) / inv.Subtotal
		} else if metaCat != "" {
			cat = metaCat
		} else {
			cat = "E"
		}
		acct, bu := kontoForTax(opts.Chart, opts.Direction, cat, bps)
		rows = append(rows, exportRow{
			Category:  cat,
			RateBps:   bps,
			Gross:     inv.Total,
			AccountNo: acct,
			BUCode:    bu,
		})
	}

	belegdatum := issueTime.Format("0201")
	wjStart := fmt.Sprintf("%d0101", issueTime.Year())
	createdTS := issueTime.Format("20060102150405000")
	yearMonth := issueTime.Format("200601")

	var csvBuf strings.Builder
	fmt.Fprintf(&csvBuf, `"EXTF";700;21;"Buchungsstapel";12;%s;;"ZH";"";"";%s;%s;%s;4;%s;%s;"";%s;1;0;0;%s;;;;;;;;;;`+"\r\n",
		createdTS, opts.ConsultantNo, opts.ClientNo, wjStart, issueTime.Format("20060102"), issueTime.Format("20060102"),
		neutralizeCSVField("zughook"), neutralizeCSVField(cur))
	csvBuf.WriteString("Umsatz (ohne Soll/Haben-Kz);Soll/Haben-Kz;WKZ Umsatz;Kurs;Basis-Umsatz;WKZ Basis-Umsatz;Konto;Gegenkonto (ohne BU-Schlüssel);BU-Schlüssel;Belegdatum;Belegfeld 1;Belegfeld 2;Skonto;Buchungstext\r\n")

	sh := "S"
	if opts.Direction == "inbound" {
		sh = "H"
	}
	bookingText := strings.TrimSpace(inv.CustomerName)
	if bookingText == "" {
		bookingText = invNum
	}
	if runes := []rune(bookingText); len(runes) > 60 {
		bookingText = string(runes[:60])
	}

	for _, row := range rows {
		gross := row.Gross
		if gross < 0 {
			gross = -gross
		}
		fmt.Fprintf(&csvBuf, "%s;%s;%s;;;%s;%s;%s;%s;%s;%s;%s;;%s\r\n",
			formatGermanDecimal(gross, 2),
			neutralizeCSVField(sh),
			neutralizeCSVField(cur),
			neutralizeCSVField(""),
			neutralizeCSVField(opts.DebtorAccount),
			neutralizeCSVField(row.AccountNo),
			neutralizeCSVField(row.BUCode),
			neutralizeCSVField(belegdatum),
			neutralizeCSVField(invNum),
			neutralizeCSVField(dueDateISO),
			neutralizeCSVField(bookingText),
		)
	}

	docType := "1"
	ledgerTag := "accountsReceivableLedger"
	if opts.Direction == "inbound" {
		docType = "2"
		ledgerTag = "accountsPayableLedger"
	}
	var docXML strings.Builder
	docXML.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	fmt.Fprintf(&docXML, `<archive xmlns="http://xml.datev.de/bedi/tps/document/v06.0" version="6.0" generatingSystem="zughook.dev">`+"\n")
	docXML.WriteString("  <header>\n")
	fmt.Fprintf(&docXML, "    <date>%s</date>\n", xmlEsc(issueTime.Format("2006-01-02T15:04:05")))
	fmt.Fprintf(&docXML, "    <description>zughook DATEV Export %s</description>\n", xmlEsc(invNum))
	fmt.Fprintf(&docXML, "    <consultantNumber>%s</consultantNumber>\n", xmlEsc(opts.ConsultantNo))
	fmt.Fprintf(&docXML, "    <clientNumber>%s</clientNumber>\n", xmlEsc(opts.ClientNo))
	docXML.WriteString("  </header>\n")
	docXML.WriteString("  <content>\n")
	docXML.WriteString("    <document>\n")
	docXML.WriteString("      <extension type=\"File\">\n")
	docXML.WriteString("        <property key=\"File\" value=\"" + xmlEsc(opts.DocumentFilename) + "\"/>\n")
	docXML.WriteString("      </extension>\n")
	docXML.WriteString("      <repository>\n")
	fmt.Fprintf(&docXML, "        <level name=\"%s\"/>\n", xmlEsc(yearMonth))
	docXML.WriteString("      </repository>\n")
	fmt.Fprintf(&docXML, "      <documentType>%s</documentType>\n", docType)
	docXML.WriteString("    </document>\n")
	docXML.WriteString("  </content>\n")
	docXML.WriteString("</archive>\n")

	var ledXML strings.Builder
	ledXML.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	ledXML.WriteString(`<LedgerImport xmlns="http://xml.datev.de/bedi/tps/ledger/v060" version="6.0" generator_info="zughook.dev" xml_data="Kopie nur zur Verbuchung berechtigt nicht zum Vorsteuerabzug">` + "\n")
	ledXML.WriteString("  <consolidate consolidatedAmount=\"" + formatISODecimal(inv.Total, 2) + "\" consolidatedDate=\"" + xmlEsc(issueDateISO) + "\" consolidatedInvoiceId=\"" + xmlEsc(invNum) + "\" consolidatedCurrency=\"" + xmlEsc(cur) + "\">\n")
	fmt.Fprintf(&ledXML, "    <%s>\n", ledgerTag)
	for _, row := range rows {
		ledXML.WriteString("      <consolidatedBooking>\n")
		fmt.Fprintf(&ledXML, "        <amount>%s</amount>\n", formatISODecimal(row.Gross, 2))
		fmt.Fprintf(&ledXML, "        <accountNo>%s</accountNo>\n", xmlEsc(row.AccountNo))
		fmt.Fprintf(&ledXML, "        <bpAccountNo>%s</bpAccountNo>\n", xmlEsc(opts.DebtorAccount))
		if row.BUCode != "" {
			fmt.Fprintf(&ledXML, "        <buCode>%s</buCode>\n", xmlEsc(row.BUCode))
		}
		fmt.Fprintf(&ledXML, "        <tax>%s</tax>\n", formatBps(row.RateBps))
		fmt.Fprintf(&ledXML, "        <information>%s</information>\n", xmlEsc(bookingText))
		fmt.Fprintf(&ledXML, "        <invoiceId>%s</invoiceId>\n", xmlEsc(invNum))
		if dueDateISO != "" {
			fmt.Fprintf(&ledXML, "        <dueDate>%s</dueDate>\n", xmlEsc(dueDateISO))
		}
		if partyVAT != "" {
			fmt.Fprintf(&ledXML, "        <vatId>%s</vatId>\n", xmlEsc(partyVAT))
		}
		ledXML.WriteString("      </consolidatedBooking>\n")
	}
	fmt.Fprintf(&ledXML, "    </%s>\n", ledgerTag)
	ledXML.WriteString("  </consolidate>\n")
	ledXML.WriteString("</LedgerImport>\n")

	safeNum := sanitizeFilenameToken(invNum)
	return &ExportResult{
		Mode:          "offline",
		Chart:         opts.Chart,
		Direction:     opts.Direction,
		CSVFilename:   fmt.Sprintf("EXTF_Buchungsstapel_%s_%s.csv", opts.Chart, safeNum),
		CSV:           csvBuf.String(),
		DocumentXML:   docXML.String(),
		LedgerXML:     ledXML.String(),
		RowCount:      len(rows),
		InvoiceNumber: invNum,
		Currency:      cur,
		GrandTotal:    formatISODecimal(inv.Total, 2),
	}, nil
}

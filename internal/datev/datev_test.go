package datev

import (
	"regexp"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestExportStripeJSONOfflineSKR03AndSKR04(t *testing.T) {
	inv := []byte(`{
		"id":"in_1","number":"INV-2026-001","currency":"eur","created":1775001600,"due_date":1777593600,
		"subtotal":10000,"tax":1900,"total":11900,
		"customer_name":"Müller & Söhne GmbH",
		"customer_tax_ids":[{"type":"eu_vat","value":"DE123456789"}],
		"total_tax_amounts":[{"amount":1900,"taxable_amount":10000,"tax_rate":{"percentage":19}}]
	}`)

	r03, err := ExportStripeJSON(inv, Options{Chart: ChartSKR03})
	if err != nil {
		t.Fatalf("SKR03 failed: %v", err)
	}
	if r03.Mode != "offline" || r03.Chart != ChartSKR03 || r03.RowCount != 1 || r03.GrandTotal != "119.00" {
		t.Fatalf("unexpected SKR03 result: %+v", r03)
	}
	if !strings.Contains(r03.CSV, `"EXTF";700`) || !strings.Contains(r03.CSV, `"8400"`) || !strings.Contains(r03.LedgerXML, "DE123456789") {
		t.Fatalf("unexpected SKR03 content: csv=%s xml=%s", r03.CSV, r03.LedgerXML)
	}

	r04, err := ExportStripeJSON(inv, Options{Chart: ChartSKR04, Direction: "inbound"})
	if err != nil {
		t.Fatalf("SKR04 inbound failed: %v", err)
	}
	if r04.Direction != "inbound" || !strings.Contains(r04.CSV, `"5400"`) || !strings.Contains(r04.LedgerXML, "accountsPayableLedger") {
		t.Fatalf("unexpected SKR04 inbound result: %+v", r04)
	}

	// Zero-tax / reverse charge / 7% reduced rate / fallback without total_tax_amounts.
	inv7 := []byte(`{"id":"in_7","currency":"eur","subtotal":10000,"tax":700,"total":10700,"customer_name":"=EvilFormula"}`)
	r7, err := ExportStripeJSON(inv7, Options{Chart: ChartSKR03})
	if err != nil || !strings.Contains(r7.CSV, `"8300"`) || !strings.Contains(r7.CSV, `"'=EvilFormula"`) {
		t.Fatalf("unexpected 7%% / formula result: r=%+v err=%v", r7, err)
	}

	invAE := []byte(`{"id":"in_ae","currency":"eur","subtotal":10000,"tax":0,"total":10000,"metadata":{"zh_tax_category":"AE"}}`)
	rAE, err := ExportStripeJSON(invAE, Options{Chart: ChartSKR04})
	if err != nil || !strings.Contains(rAE.CSV, `"4125"`) {
		t.Fatalf("unexpected AE result: r=%+v err=%v", rAE, err)
	}
}

func TestExportStripeJSONValidationAndUTF8Safety(t *testing.T) {
	umlauts := strings.Repeat("ÄÖÜäöüß", 10)
	inv := []byte(`{"id":"in_u","number":"INV\";evil","currency":"eur","created":1775001600,"total":11900,"customer_name":"` + umlauts + `"}`)

	for _, bad := range []Options{
		{ConsultantNo: "10001;=CMD()"},
		{ClientNo: "20001\r\n"},
		{DebtorAccount: "abc"},
	} {
		if _, err := ExportStripeJSON(inv, bad); err == nil {
			t.Fatalf("expected error for invalid opts %+v", bad)
		}
	}
	if _, err := ExportStripeJSON([]byte(`{"currency":"EU;R"}`), Options{}); err == nil {
		t.Fatalf("expected error for invalid currency")
	}
	if _, err := ExportStripeJSON([]byte(`{bad`), Options{}); err == nil {
		t.Fatalf("expected error for malformed JSON")
	}

	res, err := ExportStripeJSON(inv, Options{Chart: ChartSKR03})
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !utf8.ValidString(res.CSV) || !utf8.ValidString(res.LedgerXML) {
		t.Fatalf("invalid UTF-8 after umlaut truncation")
	}
	if !regexp.MustCompile(`^[A-Za-z0-9._-]+$`).MatchString(res.CSVFilename) {
		t.Fatalf("unsafe CSVFilename: %q", res.CSVFilename)
	}
}

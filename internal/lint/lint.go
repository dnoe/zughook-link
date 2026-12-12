package lint

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

// Severity describes whether a finding blocks EN 16931 / KoSIT compliance.
type Severity string

const (
	SeverityError   Severity = "error"
	SeverityWarning Severity = "warning"
)

// Finding represents a single deterministic pre-flight rule check result.
type Finding struct {
	RuleID     string   `json:"rule_id"`
	Term       string   `json:"term,omitempty"`
	Severity   Severity `json:"severity"`
	Field      string   `json:"field"`
	Message    string   `json:"message"`
	FixCommand string   `json:"fix_command,omitempty"`
}

// Report summarizes all 14 EN 16931 / BR-DE pre-flight checks on a Stripe invoice.
type Report struct {
	InvoiceID       string    `json:"invoice_id"`
	InvoiceNumber   string    `json:"invoice_number,omitempty"`
	CustomerID      string    `json:"customer_id,omitempty"`
	Ready           bool      `json:"ready"`
	ErrorCount      int       `json:"error_count"`
	WarningCount    int       `json:"warning_count"`
	ChecksRun       int       `json:"checks_run"`
	BuyerRef        string    `json:"buyer_ref,omitempty"`
	BuyerRefSource  string    `json:"buyer_ref_source,omitempty"`
	RoundingDriftCt int64     `json:"rounding_drift_cents"`
	Findings        []Finding `json:"findings"`
}

// StripeInvoice represents the subset of Stripe Invoice JSON (legacy & 2025-03-31.basil+) needed for EN 16931 checks.
type StripeInvoice struct {
	ID                   string             `json:"id"`
	Number               string             `json:"number"`
	Currency             string             `json:"currency"`
	Created              int64              `json:"created"`
	DueDate              int64              `json:"due_date"`
	PeriodStart          int64              `json:"period_start"`
	PeriodEnd            int64              `json:"period_end"`
	Status               string             `json:"status"`
	Paid                 bool               `json:"paid"`
	CollectionMethod     string             `json:"collection_method"`
	Subtotal             int64              `json:"subtotal"`
	SubtotalExcludingTax *int64             `json:"subtotal_excluding_tax"`
	Tax                  *int64             `json:"tax"`
	Total                int64              `json:"total"`
	TotalExcludingTax    *int64             `json:"total_excluding_tax"`
	AmountPaid           int64              `json:"amount_paid"`
	AmountRemaining      *int64             `json:"amount_remaining"`
	InvoicePDF           string             `json:"invoice_pdf"`
	Metadata             map[string]string  `json:"metadata"`
	CustomFields         []CustomField      `json:"custom_fields"`
	CustomerRaw          json.RawMessage    `json:"customer"`
	CustomerName         string             `json:"customer_name"`
	CustomerEmail        string             `json:"customer_email"`
	CustomerPhone        string             `json:"customer_phone"`
	CustomerAddress      *Address           `json:"customer_address"`
	CustomerTaxIDs       []TaxID            `json:"customer_tax_ids"`
	StatusTransitions    *StatusTransitions `json:"status_transitions"`
	TotalTaxAmounts      []TaxAmount        `json:"total_tax_amounts"`
	TotalTaxes           []BasilTaxEntry    `json:"total_taxes"`
	TotalDiscountAmounts []DiscountAmount   `json:"total_discount_amounts"`
	Lines                LinesWrapper       `json:"lines"`
	SellerProfile        *SellerProfile     `json:"seller_profile,omitempty"`
}

type CustomField struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

type Address struct {
	Line1      string `json:"line1"`
	Line2      string `json:"line2"`
	City       string `json:"city"`
	PostalCode string `json:"postal_code"`
	State      string `json:"state"`
	Country    string `json:"country"`
}

type TaxID struct {
	Type  string `json:"type"`
	Value string `json:"value"`
}

type StatusTransitions struct {
	FinalizedAt int64 `json:"finalized_at"`
	PaidAt      int64 `json:"paid_at"`
}

// TaxRateRef decodes either an unexpanded Stripe tax rate ID ("txr_..."), an expanded object, or null.
type TaxRateRef struct {
	ID       string
	Expanded *TaxRate
}

func (r TaxRateRef) MarshalJSON() ([]byte, error) {
	if r.Expanded != nil {
		return json.Marshal(r.Expanded)
	}
	if r.ID != "" {
		return json.Marshal(r.ID)
	}
	return []byte("null"), nil
}

func (r *TaxRateRef) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		*r = TaxRateRef{}
		return nil
	}
	if trimmed[0] == '"' {
		var id string
		if err := json.Unmarshal(trimmed, &id); err != nil {
			return err
		}
		*r = TaxRateRef{ID: strings.TrimSpace(id)}
		return nil
	}
	if trimmed[0] == '{' {
		var tr TaxRate
		if err := json.Unmarshal(trimmed, &tr); err != nil {
			return err
		}
		*r = TaxRateRef{ID: strings.TrimSpace(tr.ID), Expanded: &tr}
		return nil
	}
	return fmt.Errorf("expected tax_rate string or object, got %s", string(trimmed))
}

type TaxAmount struct {
	Amount           int64      `json:"amount"`
	Inclusive        bool       `json:"inclusive"`
	TaxableAmount    *int64     `json:"taxable_amount"`
	TaxRate          TaxRateRef `json:"tax_rate"`
	TaxabilityReason string     `json:"taxability_reason"`
}

type BasilTaxEntry struct {
	Amount           int64  `json:"amount"`
	TaxBehavior      string `json:"tax_behavior"`
	TaxableAmount    *int64 `json:"taxable_amount"`
	TaxabilityReason string `json:"taxability_reason"`
	Type             string `json:"type"`
	TaxRateDetails   *struct {
		TaxRate TaxRateRef `json:"tax_rate"`
	} `json:"tax_rate_details"`
}

type TaxRate struct {
	ID          string  `json:"id"`
	Percentage  float64 `json:"percentage"`
	Inclusive   bool    `json:"inclusive"`
	DisplayName string  `json:"display_name"`
	Country     string  `json:"country"`
}

type DiscountAmount struct {
	Amount   int64  `json:"amount"`
	Discount string `json:"discount"`
}

type LinesWrapper struct {
	Data    []InvoiceLine `json:"data"`
	HasMore bool          `json:"has_more"`
}

type LinePricing struct {
	Type              string `json:"type"`
	UnitAmountDecimal string `json:"unit_amount_decimal"`
	PriceDetails      *struct {
		Price string `json:"price"`
	} `json:"price_details"`
}

type LineParent struct {
	Type                    string `json:"type"`
	SubscriptionItemDetails *struct {
		Proration bool `json:"proration"`
	} `json:"subscription_item_details"`
	InvoiceItemDetails *struct {
		Proration bool `json:"proration"`
	} `json:"invoice_item_details"`
}

type InvoiceLine struct {
	ID          string            `json:"id"`
	Description string            `json:"description"`
	Amount      int64             `json:"amount"`
	AmountExTax *int64            `json:"amount_excluding_tax"`
	Quantity    int64             `json:"quantity"`
	Proration   bool              `json:"proration"`
	Currency    string            `json:"currency"`
	Period      *Period           `json:"period"`
	Price       *Price            `json:"price"`
	Pricing     *LinePricing      `json:"pricing"`
	Parent      *LineParent       `json:"parent"`
	TaxAmounts  []TaxAmount       `json:"tax_amounts"`
	Taxes       []BasilTaxEntry   `json:"taxes"`
	TaxRates    []TaxRate         `json:"tax_rates"`
	Discounts   []DiscountAmount  `json:"discount_amounts"`
	Metadata    map[string]string `json:"metadata"`
}

type Period struct {
	Start int64 `json:"start"`
	End   int64 `json:"end"`
}

type Price struct {
	ID          string `json:"id"`
	UnitAmount  int64  `json:"unit_amount"`
	TaxBehavior string `json:"tax_behavior"`
	Currency    string `json:"currency"`
	ProductName string `json:"product_name,omitempty"`
}

// SellerProfile overrides optional seller defaults when supplied inline.
type SellerProfile struct {
	LegalName        string `json:"legal_name,omitempty"`
	ContactName      string `json:"seller_contact_name"`
	Phone            string `json:"seller_phone"`
	Email            string `json:"seller_email"`
	IBAN             string `json:"seller_iban,omitempty"`
	VATID            string `json:"seller_vat_id,omitempty"`
	TaxNumber        string `json:"seller_tax_number,omitempty"`
	ExemptionText    string `json:"exemption_text,omitempty"`
	Country          string `json:"country,omitempty"`
	Kleinunternehmer bool   `json:"kleinunternehmer,omitempty"`
}

type expandedCustomer struct {
	ID              string            `json:"id"`
	Name            string            `json:"name"`
	Email           string            `json:"email"`
	Phone           string            `json:"phone"`
	Address         *Address          `json:"address"`
	Metadata        map[string]string `json:"metadata"`
	InvoiceSettings *struct {
		CustomFields []CustomField `json:"custom_fields"`
	} `json:"invoice_settings"`
	TaxIDs struct {
		Data []TaxID `json:"data"`
	} `json:"tax_ids"`
}

var (
	leitweg3PartRe = regexp.MustCompile(`^\d{2,12}-[0-9A-Za-z]{1,30}-\d{2}$`)
	leitweg2PartRe = regexp.MustCompile(`^\d{2,12}-\d{2}$`)
	isoDateRe      = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
	vatIDRe        = regexp.MustCompile(`^[A-Z]{2}[0-9A-Za-z+*]{2,14}$`)
	ibanShapeRe    = regexp.MustCompile(`^[A-Z]{2}[0-9]{2}[A-Z0-9]{11,30}$`)
	emailRe        = regexp.MustCompile(`^[^@\s,;]+@([^@.\s,;]+\.)+[^@.\s,;]+$`)
	iso3166Alpha2  = map[string]bool{
		"AD": true, "AE": true, "AF": true, "AG": true, "AI": true, "AL": true, "AM": true, "AO": true, "AQ": true, "AR": true, "AS": true, "AT": true, "AU": true, "AW": true, "AX": true, "AZ": true,
		"BA": true, "BB": true, "BD": true, "BE": true, "BF": true, "BG": true, "BH": true, "BI": true, "BJ": true, "BL": true, "BM": true, "BN": true, "BO": true, "BQ": true, "BR": true, "BS": true, "BT": true, "BV": true, "BW": true, "BY": true, "BZ": true,
		"CA": true, "CC": true, "CD": true, "CF": true, "CG": true, "CH": true, "CI": true, "CK": true, "CL": true, "CM": true, "CN": true, "CO": true, "CR": true, "CU": true, "CV": true, "CW": true, "CX": true, "CY": true, "CZ": true,
		"DE": true, "DJ": true, "DK": true, "DM": true, "DO": true, "DZ": true,
		"EC": true, "EE": true, "EG": true, "EH": true, "ER": true, "ES": true, "ET": true,
		"FI": true, "FJ": true, "FK": true, "FM": true, "FO": true, "FR": true,
		"GA": true, "GB": true, "GD": true, "GE": true, "GF": true, "GG": true, "GH": true, "GI": true, "GL": true, "GM": true, "GN": true, "GP": true, "GQ": true, "GR": true, "GS": true, "GT": true, "GU": true, "GW": true, "GY": true,
		"HK": true, "HM": true, "HN": true, "HR": true, "HT": true, "HU": true,
		"ID": true, "IE": true, "IL": true, "IM": true, "IN": true, "IO": true, "IQ": true, "IR": true, "IS": true, "IT": true,
		"JE": true, "JM": true, "JO": true, "JP": true,
		"KE": true, "KG": true, "KH": true, "KI": true, "KM": true, "KN": true, "KP": true, "KR": true, "KW": true, "KY": true, "KZ": true,
		"LA": true, "LB": true, "LC": true, "LI": true, "LK": true, "LR": true, "LS": true, "LT": true, "LU": true, "LV": true, "LY": true,
		"MA": true, "MC": true, "MD": true, "ME": true, "MF": true, "MG": true, "MH": true, "MK": true, "ML": true, "MM": true, "MN": true, "MO": true, "MP": true, "MQ": true, "MR": true, "MS": true, "MT": true, "MU": true, "MV": true, "MW": true, "MX": true, "MY": true, "MZ": true,
		"NA": true, "NC": true, "NE": true, "NF": true, "NG": true, "NI": true, "NL": true, "NO": true, "NP": true, "NR": true, "NU": true, "NZ": true,
		"OM": true,
		"PA": true, "PE": true, "PF": true, "PG": true, "PH": true, "PK": true, "PL": true, "PM": true, "PN": true, "PR": true, "PS": true, "PT": true, "PW": true, "PY": true,
		"QA": true,
		"RE": true, "RO": true, "RS": true, "RU": true, "RW": true,
		"SA": true, "SB": true, "SC": true, "SD": true, "SE": true, "SG": true, "SH": true, "SI": true, "SJ": true, "SK": true, "SL": true, "SM": true, "SN": true, "SO": true, "SR": true, "SS": true, "ST": true, "SV": true, "SX": true, "SY": true, "SZ": true,
		"TC": true, "TD": true, "TF": true, "TG": true, "TH": true, "TJ": true, "TK": true, "TL": true, "TM": true, "TN": true, "TO": true, "TR": true, "TT": true, "TV": true, "TW": true, "TZ": true,
		"UA": true, "UG": true, "UM": true, "US": true, "UY": true, "UZ": true,
		"VA": true, "VC": true, "VE": true, "VG": true, "VI": true, "VN": true, "VU": true,
		"WF": true, "WS": true,
		"YE": true, "YT": true,
		"ZA": true, "ZM": true, "ZW": true,
	}
	euCountries    = map[string]bool{
		"AT": true, "BE": true, "BG": true, "CY": true, "CZ": true,
		"DE": true, "DK": true, "EE": true, "EL": true, "ES": true,
		"FI": true, "FR": true, "GR": true, "HR": true, "HU": true,
		"IE": true, "IT": true, "LT": true, "LU": true, "LV": true,
		"MT": true, "NL": true, "PL": true, "PT": true, "RO": true,
		"SE": true, "SI": true, "SK": true,
	}
	iso4217Currencies = map[string]bool{
		"AED": true, "AFN": true, "ALL": true, "AMD": true, "ANG": true, "AOA": true, "ARS": true, "AUD": true,
		"AWG": true, "AZN": true, "BAM": true, "BBD": true, "BDT": true, "BGN": true, "BHD": true, "BIF": true,
		"BMD": true, "BND": true, "BOB": true, "BOV": true, "BRL": true, "BSD": true, "BTN": true, "BWP": true,
		"BYN": true, "BZD": true, "CAD": true, "CDF": true, "CHE": true, "CHF": true, "CHW": true, "CLF": true,
		"CLP": true, "CNY": true, "COP": true, "COU": true, "CRC": true, "CUC": true, "CUP": true, "CVE": true,
		"CZK": true, "DJF": true, "DKK": true, "DOP": true, "DZD": true, "EGP": true, "ERN": true, "ETB": true,
		"EUR": true, "FJD": true, "FKP": true, "GBP": true, "GEL": true, "GHS": true, "GIP": true, "GMD": true,
		"GNF": true, "GTQ": true, "GYD": true, "HKD": true, "HNL": true, "HRK": true, "HTG": true, "HUF": true,
		"IDR": true, "ILS": true, "INR": true, "IQD": true, "IRR": true, "ISK": true, "JMD": true, "JOD": true,
		"JPY": true, "KES": true, "KGS": true, "KHR": true, "KMF": true, "KPW": true, "KRW": true, "KWD": true,
		"KYD": true, "KZT": true, "LAK": true, "LBP": true, "LKR": true, "LRD": true, "LSL": true, "LYD": true,
		"MAD": true, "MDL": true, "MGA": true, "MKD": true, "MMK": true, "MNT": true, "MOP": true, "MRU": true,
		"MUR": true, "MVR": true, "MWK": true, "MXN": true, "MXV": true, "MYR": true, "MZN": true, "NAD": true,
		"NGN": true, "NIO": true, "NOK": true, "NPR": true, "NZD": true, "OMR": true, "PAB": true, "PEN": true,
		"PGK": true, "PHP": true, "PKR": true, "PLN": true, "PYG": true, "QAR": true, "RON": true, "RSD": true,
		"RUB": true, "RWF": true, "SAR": true, "SBD": true, "SCR": true, "SDG": true, "SEK": true, "SGD": true,
		"SHP": true, "SLE": true, "SLL": true, "SOS": true, "SRD": true, "SSP": true, "STN": true, "SVC": true,
		"SYP": true, "SZL": true, "THB": true, "TJS": true, "TMT": true, "TND": true, "TOP": true, "TRY": true,
		"TTD": true, "TWD": true, "TZS": true, "UAH": true, "UGX": true, "USD": true, "USN": true, "UYI": true,
		"UYU": true, "UYW": true, "UZS": true, "VED": true, "VES": true, "VND": true, "VUV": true, "WST": true,
		"XAF": true, "XCD": true, "XCG": true, "XDR": true, "XOF": true, "XPF": true, "YER": true, "ZAR": true,
		"ZMW": true, "ZWG": true, "ZWL": true,
	}
)

var standardVATRatesBps = []int64{
	0, 400, 500, 550, 600, 700, 800, 810, 900, 1000, 1070, 1200, 1300, 1400,
	1500, 1600, 1700, 1800, 1900, 2000, 2100, 2200, 2300, 2400, 2500, 2550, 2700,
}

// IsLeitwegID reports whether s matches a 2-part or 3-part Leitweg-ID shape (excluding ISO YYYY-MM-DD dates).
func IsLeitwegID(s string) bool {
	s = strings.TrimSpace(s)
	if s == "" || isoDateRe.MatchString(s) {
		return false
	}
	return leitweg3PartRe.MatchString(s) || leitweg2PartRe.MatchString(s)
}

// IsValidISO3166 reports whether code is an ISO 3166-1 alpha-2 country code.
func IsValidISO3166(code string) bool {
	return iso3166Alpha2[strings.ToUpper(strings.TrimSpace(code))]
}

// IsValidVATPrefix reports whether a 2-letter VAT ID prefix is an ISO 3166-1 country code or EL/XI.
func IsValidVATPrefix(prefix string) bool {
	p := strings.ToUpper(strings.TrimSpace(prefix))
	return iso3166Alpha2[p] || p == "EL" || p == "XI"
}

func isValidContactPhone(s string) bool {
	digits := 0
	for i := 0; i < len(s); i++ {
		if s[i] >= '0' && s[i] <= '9' {
			digits++
			if digits >= 3 {
				return true
			}
		}
	}
	return false
}

func isValidEmail(s string) bool {
	trimmed := strings.TrimSpace(s)
	return len(trimmed) <= 254 && emailRe.MatchString(trimmed)
}

func validateIBAN(raw string) error {
	clean := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(raw), " ", ""))
	if !ibanShapeRe.MatchString(clean) {
		return fmt.Errorf("invalid IBAN format %q", raw)
	}
	rearranged := clean[4:] + clean[:4]
	if mod97Alnum(rearranged) != 1 {
		return fmt.Errorf("invalid IBAN Mod 97 check digit in %q", raw)
	}
	return nil
}

// ValidateVATID validates EU/ISO VAT ID format and ISO-3166-1 (+EL/XI) prefix.
func ValidateVATID(raw string) error {
	clean := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(raw), " ", ""))
	if !vatIDRe.MatchString(clean) || !IsValidVATPrefix(clean[:2]) {
		return fmt.Errorf("invalid VAT ID format or ISO-3166 prefix %q (e.g. DE123456789)", raw)
	}
	return nil
}

// ValidateLeitwegID checks structural syntax (2-part or 3-part) and ISO 7064 Mod 97-10 check digits.
func ValidateLeitwegID(s string) error {
	s = strings.TrimSpace(s)
	if !leitweg3PartRe.MatchString(s) && !leitweg2PartRe.MatchString(s) {
		return fmt.Errorf("must match <2-12 digits>-[<1-30 alnum>-]<2 check digits>, got %q", s)
	}
	raw := strings.ReplaceAll(s, "-", "")
	if mod97Alnum(raw) != 1 {
		return fmt.Errorf("invalid ISO 7064 Mod 97-10 check digit in Leitweg-ID %q", s)
	}
	return nil
}

func mod97Alnum(s string) int {
	rem := 0
	for _, r := range strings.ToUpper(s) {
		switch {
		case r >= '0' && r <= '9':
			rem = (rem*10 + int(r-'0')) % 97
		case r >= 'A' && r <= 'Z':
			val := int(r-'A') + 10
			rem = (rem*10 + val/10) % 97
			rem = (rem*10 + val%10) % 97
		default:
			return -1
		}
	}
	return rem
}

func normalizeStripeInvoice(inv *StripeInvoice) {
	if !inv.Paid {
		if strings.EqualFold(strings.TrimSpace(inv.Status), "paid") ||
			(inv.AmountRemaining != nil && *inv.AmountRemaining == 0 && inv.AmountPaid > 0) {
			inv.Paid = true
		}
	}
	if len(inv.TotalTaxAmounts) == 0 && len(inv.TotalTaxes) > 0 {
		for _, bt := range inv.TotalTaxes {
			ta := TaxAmount{
				Amount:           bt.Amount,
				Inclusive:        strings.EqualFold(bt.TaxBehavior, "inclusive"),
				TaxableAmount:    bt.TaxableAmount,
				TaxabilityReason: bt.TaxabilityReason,
			}
			if bt.TaxRateDetails != nil {
				ta.TaxRate = bt.TaxRateDetails.TaxRate
			}
			inv.TotalTaxAmounts = append(inv.TotalTaxAmounts, ta)
		}
	}
	if inv.Tax == nil && len(inv.TotalTaxAmounts) > 0 {
		var sum int64
		for _, ta := range inv.TotalTaxAmounts {
			sum += ta.Amount
		}
		inv.Tax = &sum
	}
	for i := range inv.Lines.Data {
		l := &inv.Lines.Data[i]
		if len(l.TaxAmounts) == 0 && len(l.Taxes) > 0 {
			for _, bt := range l.Taxes {
				ta := TaxAmount{
					Amount:           bt.Amount,
					Inclusive:        strings.EqualFold(bt.TaxBehavior, "inclusive"),
					TaxableAmount:    bt.TaxableAmount,
					TaxabilityReason: bt.TaxabilityReason,
				}
				if bt.TaxRateDetails != nil {
					ta.TaxRate = bt.TaxRateDetails.TaxRate
				}
				l.TaxAmounts = append(l.TaxAmounts, ta)
			}
		}
		if !l.Proration && l.Parent != nil {
			if l.Parent.SubscriptionItemDetails != nil && l.Parent.SubscriptionItemDetails.Proration {
				l.Proration = true
			}
			if l.Parent.InvoiceItemDetails != nil && l.Parent.InvoiceItemDetails.Proration {
				l.Proration = true
			}
		}
		if l.Price == nil && l.Pricing != nil {
			p := &Price{}
			if l.Pricing.PriceDetails != nil {
				p.ID = l.Pricing.PriceDetails.Price
			}
			if dec := strings.TrimSpace(l.Pricing.UnitAmountDecimal); dec != "" {
				if f, err := strconv.ParseFloat(dec, 64); err == nil {
					p.UnitAmount = int64(math.Round(f))
				}
			}
			if len(l.TaxAmounts) > 0 {
				if l.TaxAmounts[0].Inclusive {
					p.TaxBehavior = "inclusive"
				} else if l.Taxes != nil && l.Taxes[0].TaxBehavior != "" {
					p.TaxBehavior = l.Taxes[0].TaxBehavior
				}
			}
			l.Price = p
		}
	}
}

// CheckJSON parses raw Stripe Invoice JSON and runs 14 deterministic EN 16931 / BR-DE checks.
func CheckJSON(data []byte) (*Report, error) {
	var inv StripeInvoice
	if err := json.Unmarshal(data, &inv); err != nil {
		return nil, fmt.Errorf("parse stripe invoice json: %w", err)
	}
	return CheckInvoice(&inv), nil
}

var validCustomerIDRe = regexp.MustCompile(`^cus_[A-Za-z0-9]{1,64}$`)

func safeCustomerArg(custID string) string {
	s := strings.TrimSpace(custID)
	if validCustomerIDRe.MatchString(s) {
		return s
	}
	return "cus_xxx"
}

func shellQuotePOSIX(s string) string {
	s = strings.ReplaceAll(s, "\x00", "")
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// CheckInvoice runs 14 deterministic EN 16931 / BR-DE readiness checks against a parsed StripeInvoice.
func CheckInvoice(inv *StripeInvoice) *Report {
	normalizeStripeInvoice(inv)

	cust, custID := parseExpandedCustomer(inv.CustomerRaw)
	if inv.CustomerName == "" && cust != nil {
		inv.CustomerName = cust.Name
	}
	if inv.CustomerEmail == "" && cust != nil {
		inv.CustomerEmail = cust.Email
	}
	if inv.CustomerAddress == nil && cust != nil {
		inv.CustomerAddress = cust.Address
	}
	if len(inv.CustomerTaxIDs) == 0 && cust != nil && len(cust.TaxIDs.Data) > 0 {
		inv.CustomerTaxIDs = cust.TaxIDs.Data
	}

	rep := &Report{
		InvoiceID:     inv.ID,
		InvoiceNumber: inv.Number,
		CustomerID:    custID,
		ChecksRun:     14,
		Findings:      []Finding{},
	}

	cusArg := safeCustomerArg(custID)

	// 1. BR-01 / BT-1: Invoice Number or ID
	if strings.TrimSpace(inv.Number) == "" && strings.TrimSpace(inv.ID) == "" {
		rep.Findings = append(rep.Findings, Finding{
			RuleID:   "BR-01",
			Term:     "BT-1",
			Severity: SeverityError,
			Field:    "number",
			Message:  "Missing invoice number (BT-1): finalize the Stripe invoice or populate invoice.number.",
		})
	}

	// 2. BR-02 / BT-2: Issue Date
	issueTs := inv.Created
	if inv.StatusTransitions != nil && inv.StatusTransitions.FinalizedAt > 0 {
		issueTs = inv.StatusTransitions.FinalizedAt
	}
	if issueTs <= 0 {
		rep.Findings = append(rep.Findings, Finding{
			RuleID:   "BR-02",
			Term:     "BT-2",
			Severity: SeverityError,
			Field:    "created",
			Message:  "Missing invoice issue timestamp (created / status_transitions.finalized_at).",
		})
	}

	// 3. BR-05 / BT-5: Currency Code
	if !iso4217Currencies[strings.ToUpper(strings.TrimSpace(inv.Currency))] {
		rep.Findings = append(rep.Findings, Finding{
			RuleID:   "BR-05",
			Term:     "BT-5",
			Severity: SeverityError,
			Field:    "currency",
			Message:  fmt.Sprintf("Invalid or missing ISO-4217 currency code %q.", inv.Currency),
		})
	}

	// 4. BR-DE-15 / BT-10: Buyer Reference (does NOT count customer.metadata toward readiness)
	buyerRef, buyerRefSource, custMetaOnlyRef := resolveBuyerRef(inv, cust)
	rep.BuyerRef = buyerRef
	rep.BuyerRefSource = buyerRefSource
	if buyerRef == "" {
		msg := "Missing Buyer Reference (BT-10 / Leitweg-ID or PO #). Checked invoice.metadata.zh_buyer_ref and custom_fields[Leitweg-ID|PO]."
		suggestedVal := "04011000-1234512345-06"
		if custMetaOnlyRef != "" {
			msg = fmt.Sprintf("Found %q in customer.metadata.zh_buyer_ref, which Stripe does not copy onto webhook payloads — run `zughook-link tag`.", custMetaOnlyRef)
			suggestedVal = custMetaOnlyRef
		}
		rep.Findings = append(rep.Findings, Finding{
			RuleID:     "BR-DE-15",
			Term:       "BT-10",
			Severity:   SeverityError,
			Field:      "metadata.zh_buyer_ref",
			Message:    msg,
			FixCommand: fmt.Sprintf(`zughook-link tag --customer %s --buyer-ref %s`, cusArg, shellQuotePOSIX(suggestedVal)),
		})
	} else if strings.Contains(strings.ToLower(buyerRefSource), "leitweg") || IsLeitwegID(buyerRef) {
		if err := ValidateLeitwegID(buyerRef); err != nil {
			rep.Findings = append(rep.Findings, Finding{
				RuleID:     "BR-DE-15",
				Term:       "BT-10",
				Severity:   SeverityError,
				Field:      buyerRefSource,
				Message:    fmt.Sprintf("Leitweg-ID failed validation: %v", err),
				FixCommand: fmt.Sprintf(`zughook-link tag --customer %s --buyer-ref 04011000-1234512345-06`, cusArg),
			})
		}
	}

	// 5. BR-DE-1 / BG-17: Payment Means
	if !inv.Paid && !strings.EqualFold(inv.CollectionMethod, "charge_automatically") {
		if inv.SellerProfile != nil && strings.TrimSpace(inv.SellerProfile.IBAN) == "" {
			rep.Findings = append(rep.Findings, Finding{
				RuleID:   "BR-DE-1",
				Term:     "BG-17",
				Severity: SeverityError,
				Field:    "seller_profile.seller_iban",
				Message:  "Unpaid send_invoice invoice requires Seller IBAN (UNTDID 4461 code 58) in zughook tenant seller_profile.",
			})
		}
	}

	// 6. BR-DE-2 / BG-6 & BR-DE-27 / BR-DE-28 / BR-DE-19 / BT-31 / BR-09: Seller Profile
	if inv.SellerProfile != nil {
		var missing []string
		if strings.TrimSpace(inv.SellerProfile.ContactName) == "" {
			missing = append(missing, "seller_contact_name")
		}
		if strings.TrimSpace(inv.SellerProfile.Phone) == "" {
			missing = append(missing, "seller_phone")
		}
		if strings.TrimSpace(inv.SellerProfile.Email) == "" {
			missing = append(missing, "seller_email")
		}
		if len(missing) > 0 {
			rep.Findings = append(rep.Findings, Finding{
				RuleID:   "BR-DE-2",
				Term:     "BG-6",
				Severity: SeverityError,
				Field:    "seller_profile",
				Message:  fmt.Sprintf("Missing mandatory XRechnung Seller Contact fields (BG-6 / BR-DE-2): %s.", strings.Join(missing, ", ")),
			})
		}
		if p := strings.TrimSpace(inv.SellerProfile.Phone); p != "" && !isValidContactPhone(p) {
			rep.Findings = append(rep.Findings, Finding{
				RuleID:   "BR-DE-27",
				Term:     "BT-42",
				Severity: SeverityError,
				Field:    "seller_profile.seller_phone",
				Message:  "Seller contact phone must contain at least 3 digits (BR-DE-27).",
			})
		}
		if em := strings.TrimSpace(inv.SellerProfile.Email); em != "" && !isValidEmail(em) {
			rep.Findings = append(rep.Findings, Finding{
				RuleID:   "BR-DE-28",
				Term:     "BT-43",
				Severity: SeverityError,
				Field:    "seller_profile.seller_email",
				Message:  "Seller contact email must be a single valid email address (BR-DE-28).",
			})
		}
		if ib := strings.TrimSpace(inv.SellerProfile.IBAN); ib != "" {
			if err := validateIBAN(ib); err != nil {
				rep.Findings = append(rep.Findings, Finding{
					RuleID:   "BR-DE-19",
					Term:     "BT-84",
					Severity: SeverityError,
					Field:    "seller_profile.seller_iban",
					Message:  err.Error(),
				})
			}
		}
		if v := strings.TrimSpace(inv.SellerProfile.VATID); v != "" {
			if err := ValidateVATID(v); err != nil {
				rep.Findings = append(rep.Findings, Finding{
					RuleID:   "BT-31",
					Term:     "BT-31",
					Severity: SeverityError,
					Field:    "seller_profile.seller_vat_id",
					Message:  err.Error(),
				})
			}
		}
		if c := strings.TrimSpace(inv.SellerProfile.Country); c != "" && !IsValidISO3166(c) {
			rep.Findings = append(rep.Findings, Finding{
				RuleID:   "BR-09",
				Term:     "BT-40",
				Severity: SeverityError,
				Field:    "seller_profile.country",
				Message:  "Seller country must be a valid 2-letter ISO-3166-1 alpha-2 code (BT-40).",
			})
		}
	} else {
		rep.Findings = append(rep.Findings, Finding{
			RuleID:   "BR-DE-2",
			Term:     "BG-6",
			Severity: SeverityWarning,
			Field:    "seller_profile",
			Message:  "No seller_profile embedded in JSON; ensure seller_contact_name, seller_phone, and seller_email are saved in your zughook tenant profile.",
		})
	}

	// 7. BR-DE-21 / BR-DE-28 / BT-49: Buyer Electronic Address
	if strings.TrimSpace(inv.CustomerEmail) == "" {
		rep.Findings = append(rep.Findings, Finding{
			RuleID:     "BR-DE-21",
			Term:       "BT-49",
			Severity:   SeverityError,
			Field:      "customer_email",
			Message:    "Missing buyer electronic address (customer_email / BT-49) required by XRechnung 3.0.2.",
			FixCommand: fmt.Sprintf(`stripe customers update %s -d "email=ap@example.de"`, cusArg),
		})
	} else if !isValidEmail(inv.CustomerEmail) {
		rep.Findings = append(rep.Findings, Finding{
			RuleID:     "BR-DE-28",
			Term:       "BT-49",
			Severity:   SeverityError,
			Field:      "customer_email",
			Message:    "Buyer email must be a single valid email address (BR-DE-28).",
			FixCommand: fmt.Sprintf(`stripe customers update %s -d "email=ap@example.de"`, cusArg),
		})
	}

	// 8. BR-08 / BG-7: Buyer Legal Name
	if strings.TrimSpace(inv.CustomerName) == "" {
		rep.Findings = append(rep.Findings, Finding{
			RuleID:     "BR-08",
			Term:       "BT-44",
			Severity:   SeverityError,
			Field:      "customer_name",
			Message:    "Missing buyer legal name (customer_name / BT-44).",
			FixCommand: fmt.Sprintf(`stripe customers update %s -d "name=Muster GmbH"`, cusArg),
		})
	}

	// 9. BR-10 / BT-55: Buyer Country ISO-3166-1 alpha-2
	buyerCountry := ""
	if inv.CustomerAddress != nil {
		buyerCountry = strings.ToUpper(strings.TrimSpace(inv.CustomerAddress.Country))
	}
	if !IsValidISO3166(buyerCountry) {
		rep.Findings = append(rep.Findings, Finding{
			RuleID:     "BR-10",
			Term:       "BT-55",
			Severity:   SeverityError,
			Field:      "customer_address.country",
			Message:    "Missing or invalid 2-letter ISO-3166-1 alpha-2 buyer country code (customer_address.country / BT-55).",
			FixCommand: fmt.Sprintf(`stripe customers update %s -d "address[country]=DE"`, cusArg),
		})
	}

	// 10. BR-10-POST / BT-50, BT-52 & BT-53: Buyer Address
	if inv.CustomerAddress == nil || strings.TrimSpace(inv.CustomerAddress.Line1) == "" || strings.TrimSpace(inv.CustomerAddress.PostalCode) == "" || strings.TrimSpace(inv.CustomerAddress.City) == "" {
		rep.Findings = append(rep.Findings, Finding{
			RuleID:     "BR-10-POST",
			Term:       "BT-50/BT-52/BT-53",
			Severity:   SeverityError,
			Field:      "customer_address",
			Message:    "Missing buyer address line1, postal_code, or city (BT-50/BT-52/BT-53 / BR-DE-11).",
			FixCommand: fmt.Sprintf(`stripe customers update %s -d "address[line1]=Musterstr. 1" -d "address[postal_code]=10115" -d "address[city]=Berlin"`, cusArg),
		})
	}

	// 11. BR-CO-15: Tax-inclusive 1-cent rounding drift check
	drift := detectRoundingDrift(inv)
	rep.RoundingDriftCt = drift
	if drift != 0 {
		rep.Findings = append(rep.Findings, Finding{
			RuleID:   "BR-CO-15",
			Term:     "BT-110/BT-112",
			Severity: SeverityWarning,
			Field:    "tax",
			Message:  fmt.Sprintf("Detected %+d cent tax-inclusive rounding drift between Stripe invoice.tax and EN 16931 category VAT math (BR-CO-15 / BR-S-09). zughook reconciles this automatically via 4-decimal BT-146 / BT-114.", drift),
		})
	}

	// 12. BG-26 / BT-134-135 & BR-27: Line item periods, pagination truncation & negative proration check
	if inv.Lines.HasMore {
		rep.Findings = append(rep.Findings, Finding{
			RuleID:   "STRIPE-LINES-TRUNCATED",
			Term:     "BG-25",
			Severity: SeverityError,
			Field:    "lines.has_more",
			Message:  "Stripe invoice lines are truncated (lines.has_more=true); paginate /v1/invoices/{id}/lines before conversion.",
		})
	}
	if len(inv.Lines.Data) == 0 {
		rep.Findings = append(rep.Findings, Finding{
			RuleID:   "BR-16",
			Term:     "BG-25",
			Severity: SeverityError,
			Field:    "lines.data",
			Message:  "Invoice must contain at least one line item (BG-25).",
		})
	}
	for i, line := range inv.Lines.Data {
		isProration := line.Proration || line.Amount < 0
		if isProration {
			if line.Period == nil || line.Period.Start <= 0 || line.Period.End <= 0 {
				rep.Findings = append(rep.Findings, Finding{
					RuleID:   "BG-26",
					Term:     "BT-134/BT-135",
					Severity: SeverityError,
					Field:    fmt.Sprintf("lines.data[%d].period", i),
					Message:  fmt.Sprintf("Proration/credit line %q (amount %d) is missing billing period start/end timestamps (BG-26).", line.ID, line.Amount),
				})
			} else if line.Period.Start > line.Period.End {
				rep.Findings = append(rep.Findings, Finding{
					RuleID:   "BG-26",
					Term:     "BT-134/BT-135",
					Severity: SeverityError,
					Field:    fmt.Sprintf("lines.data[%d].period", i),
					Message:  fmt.Sprintf("Line %q has invalid billing period start (%d) > end (%d) violating BG-26 / BR-CO-19.", line.ID, line.Period.Start, line.Period.End),
				})
			}
			if line.Amount < 0 && line.Price != nil && line.Price.UnitAmount < 0 {
				rep.Findings = append(rep.Findings, Finding{
					RuleID:   "BR-27",
					Term:     "BT-146",
					Severity: SeverityWarning,
					Field:    fmt.Sprintf("lines.data[%d].price.unit_amount", i),
					Message:  fmt.Sprintf("Line %q has negative unit_amount (%d); EN 16931 BR-27 forbids negative BT-146. zughook converts this to negative quantity with positive unit price.", line.ID, line.Price.UnitAmount),
				})
			}
		} else if line.Period != nil && line.Period.Start > 0 && line.Period.End > 0 && line.Period.Start > line.Period.End {
			rep.Findings = append(rep.Findings, Finding{
				RuleID:   "BG-26",
				Term:     "BT-134/BT-135",
				Severity: SeverityError,
				Field:    fmt.Sprintf("lines.data[%d].period", i),
				Message:  fmt.Sprintf("Line %q has period.start (%d) > period.end (%d).", line.ID, line.Period.Start, line.Period.End),
			})
		}
	}

	// 13. BT-72: Actual delivery / supply date (§14(4) UStG; skipped when any line carries valid BG-14 period)
	hasLinePeriod := false
	for _, l := range inv.Lines.Data {
		if l.Period != nil && l.Period.Start > 0 && l.Period.End > 0 && l.Period.Start <= l.Period.End {
			hasLinePeriod = true
			break
		}
	}
	if !hasLinePeriod && inv.PeriodEnd <= 0 && (inv.StatusTransitions == nil || inv.StatusTransitions.FinalizedAt <= 0) {
		rep.Findings = append(rep.Findings, Finding{
			RuleID:   "BT-72",
			Term:     "BT-72",
			Severity: SeverityWarning,
			Field:    "period_end",
			Message:  "Missing invoice.period_end / finalized_at for §14(4) UStG supply date (BT-72); created timestamp will be used.",
		})
	}

	// 14. BT-48 / BR-AE-02 / BR-VAT-ZERO / BR-O-MIX
	buyerVAT, custMetaOnlyVAT := resolveBuyerVAT(inv, cust)
	if buyerVAT != "" {
		cleanVAT := strings.ToUpper(strings.ReplaceAll(buyerVAT, " ", ""))
		if err := ValidateVATID(cleanVAT); err != nil {
			rep.Findings = append(rep.Findings, Finding{
				RuleID:     "BT-48",
				Term:       "BT-48",
				Severity:   SeverityError,
				Field:      "customer_tax_ids",
				Message:    err.Error(),
				FixCommand: fmt.Sprintf(`zughook-link tag --customer %s --vat-id DE123456789`, cusArg),
			})
		}
	}

	sellerCountry := "DE"
	if inv.SellerProfile != nil && strings.TrimSpace(inv.SellerProfile.Country) != "" {
		sellerCountry = strings.ToUpper(strings.TrimSpace(inv.SellerProfile.Country))
	}
	emittedBRAE02 := false
	emittedBRVATZero := false
	if buyerVAT == "" {
		taxVal := int64(0)
		if inv.Tax != nil {
			taxVal = *inv.Tax
		}
		explicitCat := ""
		if inv.Metadata != nil {
			explicitCat = strings.ToUpper(strings.TrimSpace(inv.Metadata["zh_tax_category"]))
		}
		// Non-EU -> category O (not subject to EU VAT); only EU cross-border needs buyer EU VAT for AE.
		if buyerCountry != "" && buyerCountry != sellerCountry && euCountries[buyerCountry] && taxVal == 0 && inv.Total > 0 &&
			(explicitCat == "" || explicitCat == "AE") && (inv.SellerProfile == nil || !inv.SellerProfile.Kleinunternehmer) {
			msg := fmt.Sprintf("Zero-VAT cross-border EU B2B invoice (%s -> %s) requires Buyer EU VAT ID (BT-48) for Reverse Charge.", sellerCountry, buyerCountry)
			suggested := fmt.Sprintf("%s123456789", buyerCountry)
			if custMetaOnlyVAT != "" {
				msg = fmt.Sprintf("Buyer VAT ID %q found in customer.metadata, which Stripe does not copy onto webhook payloads — run `zughook-link tag --vat-id`.", custMetaOnlyVAT)
				suggested = custMetaOnlyVAT
			}
			rep.Findings = append(rep.Findings, Finding{
				RuleID:     "BR-AE-02",
				Term:       "BT-48",
				Severity:   SeverityError,
				Field:      "customer_tax_ids",
				Message:    msg,
				FixCommand: fmt.Sprintf(`zughook-link tag --customer %s --vat-id %s`, cusArg, shellQuotePOSIX(suggested)),
			})
			emittedBRAE02 = true
		}
	}

	if len(inv.Lines.Data) > 0 {
		defaultBps := resolveInvoiceDefaultRateBps(inv)
		seenCats := map[string]bool{}
		for _, line := range inv.Lines.Data {
			rateBps := resolveInvoiceLineRateBps(&line, defaultBps)
			if rateBps > 0 {
				seenCats["S"] = true
				continue
			}
			cat, zeroRule := classifyZeroLine(inv, &line, sellerCountry, buyerCountry, buyerVAT, custMetaOnlyVAT)
			if cat != "" {
				seenCats[cat] = true
			}
			if zeroRule != nil {
				switch zeroRule.RuleID {
				case "BR-AE-02":
					if !emittedBRAE02 {
						if zeroRule.FixCommand == "" {
							suggested := "FR123456789"
							if len(buyerCountry) == 2 {
								suggested = buyerCountry + "123456789"
							}
							if custMetaOnlyVAT != "" {
								suggested = custMetaOnlyVAT
							}
							zeroRule.FixCommand = fmt.Sprintf(`zughook-link tag --customer %s --vat-id %s`, cusArg, shellQuotePOSIX(suggested))
						}
						rep.Findings = append(rep.Findings, *zeroRule)
						emittedBRAE02 = true
					}
				case "BR-VAT-ZERO":
					if !emittedBRVATZero {
						rep.Findings = append(rep.Findings, *zeroRule)
						emittedBRVATZero = true
					}
				default:
					rep.Findings = append(rep.Findings, *zeroRule)
				}
			}
		}
		if seenCats["O"] && len(seenCats) > 1 {
			rep.Findings = append(rep.Findings, Finding{
				RuleID:   "BR-O-MIX",
				Severity: SeverityError,
				Field:    "lines.data",
				Message:  "VAT category O (Not subject to VAT) cannot be mixed with other VAT categories (S/AE/E/G/Z) on the same invoice (BR-O-11..14).",
			})
		}
	}

	for _, f := range rep.Findings {
		if f.Severity == SeverityError {
			rep.ErrorCount++
		} else {
			rep.WarningCount++
		}
	}
	rep.Ready = rep.ErrorCount == 0
	return rep
}

func parseExpandedCustomer(raw json.RawMessage) (*expandedCustomer, string) {
	if len(raw) == 0 {
		return nil, ""
	}
	var idStr string
	if err := json.Unmarshal(raw, &idStr); err == nil {
		return nil, strings.TrimSpace(idStr)
	}
	var cust expandedCustomer
	if err := json.Unmarshal(raw, &cust); err == nil {
		return &cust, strings.TrimSpace(cust.ID)
	}
	return nil, ""
}

func resolveBuyerRef(inv *StripeInvoice, cust *expandedCustomer) (val, source, custMetaOnly string) {
	if inv.Metadata != nil {
		if v := strings.TrimSpace(inv.Metadata["zh_buyer_ref"]); v != "" {
			return v, "invoice.metadata.zh_buyer_ref", ""
		}
	}
	for _, cf := range inv.CustomFields {
		name := strings.ToLower(strings.TrimSpace(cf.Name))
		if name == "leitweg-id" || name == "leitweg_id" || name == "po" || name == "bestellnummer" || name == "buyer_reference" {
			if v := strings.TrimSpace(cf.Value); v != "" {
				return v, "invoice.custom_fields." + name, ""
			}
		}
	}
	if cust != nil && cust.InvoiceSettings != nil {
		for _, cf := range cust.InvoiceSettings.CustomFields {
			name := strings.ToLower(strings.TrimSpace(cf.Name))
			if name == "leitweg-id" || name == "leitweg_id" || name == "po" || name == "bestellnummer" || name == "buyer_reference" {
				if v := strings.TrimSpace(cf.Value); v != "" {
					return v, "customer.invoice_settings.custom_fields." + name, ""
				}
			}
		}
	}
	if cust != nil && cust.Metadata != nil {
		if v := strings.TrimSpace(cust.Metadata["zh_buyer_ref"]); v != "" {
			return "", "", v
		}
	}
	return "", "", ""
}

func resolveBuyerVAT(inv *StripeInvoice, cust *expandedCustomer) (euVAT, custMetaOnly string) {
	for _, tid := range inv.CustomerTaxIDs {
		v := strings.TrimSpace(tid.Value)
		if v == "" {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(tid.Type), "eu_vat") {
			return strings.ToUpper(strings.ReplaceAll(v, " ", "")), ""
		}
	}
	if inv.Metadata != nil {
		if v := strings.TrimSpace(inv.Metadata["zh_vat_id"]); v != "" {
			return strings.ToUpper(strings.ReplaceAll(v, " ", "")), ""
		}
	}
	if cust != nil && cust.Metadata != nil {
		if v := strings.TrimSpace(cust.Metadata["zh_vat_id"]); v != "" {
			return "", strings.ToUpper(strings.ReplaceAll(v, " ", ""))
		}
	}
	return "", ""
}

func deriveRateBps(amount int64, taxableAmount *int64, inclusive bool) (int64, bool) {
	if taxableAmount == nil {
		return 0, false
	}
	base := *taxableAmount
	if base < 0 {
		base = -base
	}
	absAmt := amount
	if absAmt < 0 {
		absAmt = -absAmt
	}
	if absAmt == 0 {
		return 0, true
	}
	if base == 0 {
		return 0, false
	}
	cand := roundDivHalfUp(absAmt*10000, base)
	for _, k := range standardVATRatesBps {
		if cand == k || cand == k-1 || cand == k+1 {
			return k, true
		}
	}
	if inclusive && base > absAmt {
		cand2 := roundDivHalfUp(absAmt*10000, base-absAmt)
		for _, k := range standardVATRatesBps {
			if cand2 == k || cand2 == k-1 || cand2 == k+1 {
				return k, true
			}
		}
	}
	return cand, true
}

func resolveInvoiceDefaultRateBps(inv *StripeInvoice) int64 {
	for _, ta := range inv.TotalTaxAmounts {
		if ta.TaxRate.Expanded != nil && ta.TaxRate.Expanded.Percentage > 0 {
			return int64(math.Round(ta.TaxRate.Expanded.Percentage * 100))
		}
		if d, ok := deriveRateBps(ta.Amount, ta.TaxableAmount, ta.Inclusive); ok && d > 0 {
			return d
		}
	}
	for _, l := range inv.Lines.Data {
		for _, tr := range l.TaxRates {
			if tr.Percentage > 0 {
				return int64(math.Round(tr.Percentage * 100))
			}
		}
		for _, ta := range l.TaxAmounts {
			if ta.TaxRate.Expanded != nil && ta.TaxRate.Expanded.Percentage > 0 {
				return int64(math.Round(ta.TaxRate.Expanded.Percentage * 100))
			}
			if d, ok := deriveRateBps(ta.Amount, ta.TaxableAmount, ta.Inclusive); ok && d > 0 {
				return d
			}
		}
	}
	if inv.Tax != nil && *inv.Tax != 0 {
		netBase := inv.Subtotal
		if netBase == 0 {
			for _, l := range inv.Lines.Data {
				netBase += l.Amount
			}
		}
		if netBase != 0 {
			if d, ok := deriveRateBps(*inv.Tax, &netBase, false); ok && d > 0 {
				return d
			}
		}
		return 1900
	}
	return 0
}

func resolveInvoiceLineRateBps(l *InvoiceLine, defaultBps int64) int64 {
	for _, tr := range l.TaxRates {
		return int64(math.Round(tr.Percentage * 100))
	}
	for _, ta := range l.TaxAmounts {
		if ta.TaxRate.Expanded != nil {
			return int64(math.Round(ta.TaxRate.Expanded.Percentage * 100))
		}
		if d, ok := deriveRateBps(ta.Amount, ta.TaxableAmount, ta.Inclusive); ok {
			return d
		}
	}
	return defaultBps
}

func classifyZeroLine(inv *StripeInvoice, line *InvoiceLine, sellerCountry, buyerCountry, buyerVAT, custMetaOnlyVAT string) (string, *Finding) {
	if inv.Metadata != nil {
		switch strings.ToUpper(strings.TrimSpace(inv.Metadata["zh_tax_category"])) {
		case "O", "AE", "E", "G", "Z":
			return strings.ToUpper(strings.TrimSpace(inv.Metadata["zh_tax_category"])), nil
		}
	}
	taxReason := ""
	for _, ta := range line.TaxAmounts {
		if strings.TrimSpace(ta.TaxabilityReason) != "" {
			taxReason = strings.ToLower(strings.TrimSpace(ta.TaxabilityReason))
			break
		}
	}
	if taxReason == "" {
		for _, ta := range inv.TotalTaxAmounts {
			if strings.TrimSpace(ta.TaxabilityReason) != "" {
				taxReason = strings.ToLower(strings.TrimSpace(ta.TaxabilityReason))
				break
			}
		}
	}
	switch taxReason {
	case "reverse_charge":
		return "AE", nil
	case "not_subject_to_tax", "excluded_territory", "not_collecting", "portion_not_subject_to_tax":
		return "O", nil
	case "zero_rated":
		return "Z", nil
	case "customer_exempt", "product_exempt":
		exText := ""
		if inv.Metadata != nil {
			exText = strings.TrimSpace(inv.Metadata["zh_exemption_reason"])
		}
		if exText == "" && inv.SellerProfile != nil {
			exText = strings.TrimSpace(inv.SellerProfile.ExemptionText)
		}
		if exText == "" {
			return "E", &Finding{
				RuleID:   "BR-VAT-ZERO",
				Term:     "BT-120",
				Severity: SeverityError,
				Field:    "seller_profile.exemption_text",
				Message:  fmt.Sprintf("Stripe taxability_reason=%q requires exemption reason text in seller_profile.exemption_text or metadata[zh_exemption_reason].", taxReason),
			}
		}
		return "E", nil
	}
	if inv.SellerProfile != nil && inv.SellerProfile.Kleinunternehmer {
		return "E", nil
	}
	if buyerCountry != "" && !euCountries[buyerCountry] {
		return "O", nil
	}
	if buyerCountry != "" && buyerCountry != sellerCountry && euCountries[buyerCountry] {
		if buyerVAT != "" {
			return "AE", nil
		}
		msg := fmt.Sprintf("Zero-VAT cross-border EU B2B invoice (%s -> %s) requires Buyer EU VAT ID (BT-48) for Reverse Charge.", sellerCountry, buyerCountry)
		if custMetaOnlyVAT != "" {
			msg = fmt.Sprintf("Buyer VAT ID %q found in customer.metadata, which Stripe does not copy onto webhook payloads — run `zughook-link tag --vat-id`.", custMetaOnlyVAT)
		}
		return "", &Finding{
			RuleID:   "BR-AE-02",
			Term:     "BT-48",
			Severity: SeverityError,
			Field:    "customer_tax_ids",
			Message:  msg,
		}
	}
	return "", &Finding{
		RuleID:   "BR-VAT-ZERO",
		Term:     "BT-118",
		Severity: SeverityError,
		Field:    "metadata.zh_tax_category",
		Message:  "Cannot determine zero-rate VAT legal basis; enable seller Kleinunternehmer or set metadata[zh_tax_category] (O, AE, E, G, or Z).",
	}
}

// detectRoundingDrift checks whether Stripe's invoice.tax differs from category-level round(taxableBasis * rate).
func detectRoundingDrift(inv *StripeInvoice) int64 {
	if len(inv.TotalTaxAmounts) == 0 {
		return 0
	}
	stripeTax := int64(0)
	if inv.Tax != nil {
		stripeTax = *inv.Tax
	} else {
		for _, ta := range inv.TotalTaxAmounts {
			stripeTax += ta.Amount
		}
	}

	var totalInclusive bool
	var defaultRateBps int64
	for _, ta := range inv.TotalTaxAmounts {
		if ta.Inclusive {
			totalInclusive = true
		}
		r := int64(0)
		if ta.TaxRate.Expanded != nil && ta.TaxRate.Expanded.Percentage > 0 {
			r = int64(math.Round(ta.TaxRate.Expanded.Percentage * 100))
		} else if d, ok := deriveRateBps(ta.Amount, ta.TaxableAmount, ta.Inclusive); ok && d > 0 {
			r = d
		}
		if r > 0 && defaultRateBps == 0 {
			defaultRateBps = r
		}
	}
	if !totalInclusive || defaultRateBps == 0 {
		return 0
	}

	netByRate := map[int64]int64{}
	grossByRate := map[int64]int64{}
	var totalGross int64
	for _, l := range inv.Lines.Data {
		lineRate := defaultRateBps
		if len(l.TaxRates) > 0 && l.TaxRates[0].Percentage > 0 {
			lineRate = int64(math.Round(l.TaxRates[0].Percentage * 100))
		} else if len(l.TaxAmounts) > 0 {
			ta := l.TaxAmounts[0]
			if ta.TaxRate.Expanded != nil && ta.TaxRate.Expanded.Percentage > 0 {
				lineRate = int64(math.Round(ta.TaxRate.Expanded.Percentage * 100))
			} else if d, ok := deriveRateBps(ta.Amount, ta.TaxableAmount, ta.Inclusive); ok && d > 0 {
				lineRate = d
			}
		}
		if l.Price != nil && l.Price.TaxBehavior == "exclusive" {
			netByRate[lineRate] += l.Amount
		} else if l.AmountExTax != nil {
			netByRate[lineRate] += *l.AmountExTax
		} else {
			netByRate[lineRate] += roundDivHalfUp(l.Amount*10000, 10000+lineRate)
		}
		grossByRate[lineRate] += l.Amount
		totalGross += l.Amount
	}
	if len(inv.TotalDiscountAmounts) > 0 {
		var discGross int64
		for _, d := range inv.TotalDiscountAmounts {
			discGross += d.Amount
		}
		if len(netByRate) <= 1 {
			r := defaultRateBps
			for k := range netByRate {
				r = k
			}
			for _, d := range inv.TotalDiscountAmounts {
				netByRate[r] -= roundDivHalfUp(d.Amount*10000, 10000+r)
			}
		} else if totalGross > 0 && discGross > 0 {
			rem := discGross
			var maxRate int64
			var maxGross int64 = -1
			for r, g := range grossByRate {
				if g > maxGross {
					maxGross = g
					maxRate = r
				}
			}
			for r, g := range grossByRate {
				if r == maxRate {
					continue
				}
				share := roundDivHalfUp(discGross*g, totalGross)
				rem -= share
				netByRate[r] -= roundDivHalfUp(share*10000, 10000+r)
			}
			netByRate[maxRate] -= roundDivHalfUp(rem*10000, 10000+maxRate)
		}
	}
	var netSum, expectedTax int64
	for r, n := range netByRate {
		netSum += n
		expectedTax += roundDivHalfUp(n*r, 10000)
	}
	if expectedTax == stripeTax && netSum+expectedTax == inv.Total {
		return 0
	}
	return (netSum + expectedTax) - inv.Total
}

func roundDivHalfUp(num, den int64) int64 {
	if den <= 0 {
		return 0
	}
	if num >= 0 {
		return (num + den/2) / den
	}
	return -((-num + den/2) / den)
}

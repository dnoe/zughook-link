package lint

import (
	"bytes"
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"
	_ "time/tzdata"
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
	Subtotal             *int64             `json:"subtotal"`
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
	ShippingDetails      *ShippingDetails   `json:"shipping_details,omitempty"`
	CustomerShipping     *ShippingDetails   `json:"customer_shipping,omitempty"`
	PaymentIntent        json.RawMessage    `json:"payment_intent,omitempty"`
	Payments             json.RawMessage    `json:"payments,omitempty"`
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

type ShippingDetails struct {
	Name    string   `json:"name,omitempty"`
	Address *Address `json:"address,omitempty"`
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
	Street           string `json:"street,omitempty"`
	City             string `json:"city,omitempty"`
	PostalCode       string `json:"postal_code,omitempty"`
	ContactName      string `json:"seller_contact_name"`
	Phone            string `json:"seller_phone"`
	Email            string `json:"seller_email"`
	IBAN             string `json:"seller_iban,omitempty"`
	BIC              string `json:"seller_bic,omitempty"`
	VATID            string `json:"seller_vat_id,omitempty"`
	TaxNumber        string `json:"seller_tax_number,omitempty"`
	ExemptionText    string `json:"exemption_text,omitempty"`
	Country          string `json:"country,omitempty"`
	Timezone         string `json:"timezone,omitempty"`
	Kleinunternehmer bool   `json:"kleinunternehmer,omitempty"`
}

type expandedCustomer struct {
	ID              string            `json:"id"`
	Name            string            `json:"name"`
	Email           string            `json:"email"`
	Phone           string            `json:"phone"`
	Address         *Address          `json:"address"`
	Shipping        *ShippingDetails  `json:"shipping"`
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
	bicRe          = regexp.MustCompile(`^[A-Z]{4}[A-Z]{2}[A-Z0-9]{2}([A-Z0-9]{3})?$`)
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
	euCountries = map[string]bool{
		"AT": true, "BE": true, "BG": true, "CY": true, "CZ": true,
		"DE": true, "DK": true, "EE": true, "EL": true, "ES": true,
		"FI": true, "FR": true, "GR": true, "HR": true, "HU": true,
		"IE": true, "IT": true, "LT": true, "LU": true, "LV": true,
		"MT": true, "NL": true, "PL": true, "PT": true, "RO": true,
		"SE": true, "SI": true, "SK": true,
	}
	iso4217StripeExponents = map[string]int{
		// 0-decimal in Stripe
		"BIF": 0, "CLP": 0, "DJF": 0, "GNF": 0, "JPY": 0, "KMF": 0,
		"KRW": 0, "MGA": 0, "PYG": 0, "RWF": 0, "VND": 0,
		"VUV": 0, "XAF": 0, "XOF": 0, "XPF": 0,

		// 3-decimal in Stripe
		"BHD": 3, "JOD": 3, "KWD": 3, "OMR": 3, "TND": 3,

		// 4-decimal in Stripe
		"CLF": 4,

		// 2-decimal in Stripe (including Stripe's HUF, ISK, TWD, UGX)
		"AED": 2, "AFN": 2, "ALL": 2, "AMD": 2, "ANG": 2, "AOA": 2,
		"ARS": 2, "AUD": 2, "AWG": 2, "AZN": 2, "BAM": 2, "BBD": 2,
		"BDT": 2, "BGN": 2, "BMD": 2, "BND": 2, "BOB": 2, "BOV": 2,
		"BRL": 2, "BSD": 2, "BTN": 2, "BWP": 2, "BYN": 2, "BZD": 2,
		"CAD": 2, "CDF": 2, "CHE": 2, "CHF": 2, "CHW": 2, "CNY": 2,
		"COP": 2, "COU": 2, "CRC": 2, "CUC": 2, "CUP": 2, "CVE": 2,
		"CZK": 2, "DKK": 2, "DOP": 2, "DZD": 2, "EGP": 2, "ERN": 2,
		"ETB": 2, "EUR": 2, "FJD": 2, "FKP": 2, "GBP": 2, "GEL": 2,
		"GHS": 2, "GIP": 2, "GMD": 2, "GTQ": 2, "GYD": 2, "HKD": 2,
		"HNL": 2, "HRK": 2, "HTG": 2, "HUF": 2, "IDR": 2, "ILS": 2,
		"INR": 2, "IQD": 2, "IRR": 2, "ISK": 2, "JMD": 2, "KES": 2,
		"KGS": 2, "KHR": 2, "KPW": 2, "KYD": 2, "KZT": 2, "LAK": 2,
		"LBP": 2, "LKR": 2, "LRD": 2, "LSL": 2, "LYD": 2, "MAD": 2,
		"MDL": 2, "MKD": 2, "MMK": 2, "MNT": 2, "MOP": 2, "MRU": 2,
		"MUR": 2, "MVR": 2, "MWK": 2, "MXN": 2, "MXV": 2, "MYR": 2,
		"MZN": 2, "NAD": 2, "NGN": 2, "NIO": 2, "NOK": 2, "NPR": 2,
		"NZD": 2, "PAB": 2, "PEN": 2, "PGK": 2, "PHP": 2, "PKR": 2,
		"PLN": 2, "QAR": 2, "RON": 2, "RSD": 2, "RUB": 2, "SAR": 2,
		"SBD": 2, "SCR": 2, "SDG": 2, "SEK": 2, "SGD": 2, "SHP": 2,
		"SLE": 2, "SLL": 2, "SOS": 2, "SRD": 2, "SSP": 2, "STN": 2,
		"SVC": 2, "SYP": 2, "SZL": 2, "THB": 2, "TJS": 2, "TMT": 2,
		"TOP": 2, "TRY": 2, "TTD": 2, "TWD": 2, "TZS": 2, "UAH": 2, "UGX": 2,
		"USD": 2, "USN": 2, "UYI": 2, "UYU": 2, "UYW": 2, "UZS": 2,
		"VED": 2, "VES": 2, "WST": 2, "XCD": 2, "XCG": 2, "XDR": 2,
		"YER": 2, "ZAR": 2, "ZMW": 2, "ZWG": 2, "ZWL": 2,
	}
)

// CurrencyStripeExponent returns Stripe's minor-unit decimal exponent for an ISO-4217 code.
func CurrencyStripeExponent(code string) (int, bool) {
	exp, ok := iso4217StripeExponents[strings.ToUpper(strings.TrimSpace(code))]
	return exp, ok
}

// IsValidISO4217 reports whether code is a recognized ISO-4217 currency code.
func IsValidISO4217(code string) bool {
	_, ok := CurrencyStripeExponent(code)
	return ok
}

func scaleMinorToCents(amount int64, exp int) int64 {
	switch exp {
	case 0:
		return amount * 100
	case 3:
		return roundDivHalfUp(amount, 10)
	case 4:
		return roundDivHalfUp(amount, 100)
	default:
		return amount
	}
}

func scaleMinorPtrToCents(p *int64, exp int) *int64 {
	if p == nil || exp == 2 {
		return p
	}
	v := scaleMinorToCents(*p, exp)
	return &v
}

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

// IsValidContactPhone reports whether s contains at least 3 ASCII digits per KoSIT BR-DE-27.
func IsValidContactPhone(s string) bool {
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

// IsValidEmail reports whether s is a single valid email address per KoSIT BR-DE-28.
func IsValidEmail(s string) bool {
	trimmed := strings.TrimSpace(s)
	return len(trimmed) <= 254 && emailRe.MatchString(trimmed)
}

// ValidateIBAN checks ISO 13616 structure and Mod 97-10 check digits.
func ValidateIBAN(raw string) error {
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

// ValidateBIC validates SWIFT/BIC format (8 or 11 characters).
func ValidateBIC(raw string) error {
	clean := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(raw), " ", ""))
	if !bicRe.MatchString(clean) {
		return fmt.Errorf("invalid BIC format %q (expected 8 or 11 alphanumeric characters)", raw)
	}
	return nil
}

func isValidContactPhone(s string) bool { return IsValidContactPhone(s) }
func isValidEmail(s string) bool        { return IsValidEmail(s) }
func validateIBAN(raw string) error     { return ValidateIBAN(raw) }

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
				} else if len(l.Taxes) > 0 && l.Taxes[0].TaxBehavior != "" {
					p.TaxBehavior = l.Taxes[0].TaxBehavior
				}
			}
			l.Price = p
		}
		if l.AmountExTax == nil && len(l.Taxes) > 0 && len(l.Discounts) == 0 && len(inv.TotalDiscountAmounts) == 0 {
			allIncl := true
			hasNonZeroTax := false
			var lineTaxSum int64
			for _, bt := range l.Taxes {
				if !strings.EqualFold(bt.TaxBehavior, "inclusive") {
					allIncl = false
					break
				}
				if bt.Amount != 0 {
					hasNonZeroTax = true
				}
				lineTaxSum += bt.Amount
			}
			if allIncl && hasNonZeroTax {
				ex := l.Amount - lineTaxSum
				l.AmountExTax = &ex
			}
		}
	}
	scaleStripeInvoiceMonetaryAmounts(inv)
}

func scaleStripeInvoiceMonetaryAmounts(inv *StripeInvoice) {
	exp, ok := CurrencyStripeExponent(inv.Currency)
	if !ok || exp == 2 {
		return
	}
	inv.Subtotal = scaleMinorPtrToCents(inv.Subtotal, exp)
	inv.SubtotalExcludingTax = scaleMinorPtrToCents(inv.SubtotalExcludingTax, exp)
	inv.Tax = scaleMinorPtrToCents(inv.Tax, exp)
	inv.Total = scaleMinorToCents(inv.Total, exp)
	inv.TotalExcludingTax = scaleMinorPtrToCents(inv.TotalExcludingTax, exp)
	inv.AmountPaid = scaleMinorToCents(inv.AmountPaid, exp)
	inv.AmountRemaining = scaleMinorPtrToCents(inv.AmountRemaining, exp)
	for i := range inv.TotalTaxAmounts {
		inv.TotalTaxAmounts[i].Amount = scaleMinorToCents(inv.TotalTaxAmounts[i].Amount, exp)
		inv.TotalTaxAmounts[i].TaxableAmount = scaleMinorPtrToCents(inv.TotalTaxAmounts[i].TaxableAmount, exp)
	}
	for i := range inv.TotalDiscountAmounts {
		inv.TotalDiscountAmounts[i].Amount = scaleMinorToCents(inv.TotalDiscountAmounts[i].Amount, exp)
	}
	for i := range inv.Lines.Data {
		l := &inv.Lines.Data[i]
		l.Amount = scaleMinorToCents(l.Amount, exp)
		l.AmountExTax = scaleMinorPtrToCents(l.AmountExTax, exp)
		if l.Price != nil {
			l.Price.UnitAmount = scaleMinorToCents(l.Price.UnitAmount, exp)
		}
		for j := range l.TaxAmounts {
			l.TaxAmounts[j].Amount = scaleMinorToCents(l.TaxAmounts[j].Amount, exp)
			l.TaxAmounts[j].TaxableAmount = scaleMinorPtrToCents(l.TaxAmounts[j].TaxableAmount, exp)
		}
		for j := range l.Discounts {
			l.Discounts[j].Amount = scaleMinorToCents(l.Discounts[j].Amount, exp)
		}
	}
}

func reconcileSubtotalFinding(inv *StripeInvoice) *Finding {
	if inv == nil || inv.Subtotal == nil || len(inv.Lines.Data) == 0 {
		return nil
	}
	sub := *inv.Subtotal
	var rawLineSum, rawTotalDiscSum, rawLineDiscSum int64
	for _, l := range inv.Lines.Data {
		rawLineSum += l.Amount
		for _, da := range l.Discounts {
			rawLineDiscSum += da.Amount
		}
	}
	for _, d := range inv.TotalDiscountAmounts {
		rawTotalDiscSum += d.Amount
	}
	if sub == rawLineSum ||
		(rawTotalDiscSum > 0 && sub == rawLineSum-rawTotalDiscSum) ||
		(rawLineDiscSum > 0 && sub == rawLineSum-rawLineDiscSum) {
		return nil
	}
	diff := sub - rawLineSum
	absDiff := diff
	if absDiff < 0 {
		absDiff = -absDiff
	}
	maxTol := int64(5)
	if n := int64(len(inv.Lines.Data)) * 2; n > maxTol {
		maxTol = n
	}
	if exp, ok := CurrencyStripeExponent(inv.Currency); ok && exp >= 3 {
		for e := 2; e < exp; e++ {
			maxTol *= 10
		}
	}
	if absDiff > maxTol {
		return &Finding{
			RuleID: "STRIPE-SUBTOTAL-MISMATCH", Term: "BT-106", Severity: SeverityError, Field: "subtotal",
			Message: fmt.Sprintf("Stripe subtotal (%d) differs from sum of lines.data[].amount (%d) by %+d minor unit(s), exceeding tolerance (%d) — verify paginated lines.",
				sub, rawLineSum, diff, maxTol),
		}
	}
	return nil
}

func hasFundingIBAN(inv *StripeInvoice) bool {
	checkPI := func(raw json.RawMessage) bool {
		if len(raw) == 0 || bytes.Equal(bytes.TrimSpace(raw), []byte("null")) || bytes.TrimSpace(raw)[0] != '{' {
			return false
		}
		var pi struct {
			NextAction *struct {
				DisplayBankTransferInstructions *struct {
					FinancialAddresses []struct {
						IBAN *struct {
							IBAN string `json:"iban"`
						} `json:"iban"`
					} `json:"financial_addresses"`
				} `json:"display_bank_transfer_instructions"`
			} `json:"next_action"`
		}
		if json.Unmarshal(raw, &pi) != nil || pi.NextAction == nil || pi.NextAction.DisplayBankTransferInstructions == nil {
			return false
		}
		for _, fa := range pi.NextAction.DisplayBankTransferInstructions.FinancialAddresses {
			if fa.IBAN != nil && strings.TrimSpace(fa.IBAN.IBAN) != "" {
				return true
			}
		}
		return false
	}
	if len(inv.Payments) > 0 {
		var pList struct {
			Data []struct {
				Payment *struct {
					PaymentIntent json.RawMessage `json:"payment_intent"`
				} `json:"payment"`
			} `json:"data"`
		}
		if json.Unmarshal(inv.Payments, &pList) == nil {
			for _, p := range pList.Data {
				if p.Payment != nil && checkPI(p.Payment.PaymentIntent) {
					return true
				}
			}
		}
	}
	return checkPI(inv.PaymentIntent)
}

// CheckJSON parses raw Stripe Invoice JSON and runs 14 deterministic EN 16931 / BR-DE checks.
func CheckJSON(data []byte) (*Report, error) {
	var env struct {
		Object string `json:"object"`
		Type   string `json:"type"`
		Data   struct {
			Object json.RawMessage `json:"object"`
		} `json:"data"`
	}
	if err := json.Unmarshal(data, &env); err == nil && env.Object == "event" && len(env.Data.Object) > 0 {
		return nil, fmt.Errorf("input appears to be a Stripe webhook event envelope (%q); pass .data.object instead", env.Type)
	}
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
	if inv != nil {
		if raw, err := json.Marshal(inv); err == nil {
			var cloned StripeInvoice
			if err := json.Unmarshal(raw, &cloned); err == nil {
				inv = &cloned
			}
		}
	}
	subtotalFinding := reconcileSubtotalFinding(inv)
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
	if inv.CustomerShipping == nil && cust != nil && cust.Shipping != nil {
		inv.CustomerShipping = cust.Shipping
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
	if !IsValidISO4217(inv.Currency) {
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

	// 5. BR-DE-1 / BG-17: Payment Means (accounting for bank-transfer FundingIBAN; warning when falling back to PaymentMeansCode "1")
	if !inv.Paid && !strings.EqualFold(inv.CollectionMethod, "charge_automatically") && !hasFundingIBAN(inv) {
		if inv.SellerProfile != nil && strings.TrimSpace(inv.SellerProfile.IBAN) == "" {
			rep.Findings = append(rep.Findings, Finding{
				RuleID:   "BR-DE-1",
				Term:     "BG-17",
				Severity: SeverityWarning,
				Field:    "seller_profile.seller_iban",
				Message:  "Unpaid send_invoice invoice without bank-transfer FundingIBAN or Seller IBAN falls back to PaymentMeansCode 1; set seller_iban for SEPA code 58.",
			})
		}
	}

	// 6. Seller Profile checks (full validation when entity fields supplied, plus BIC/Timezone/contact/IBAN/VAT/country)
	if inv.SellerProfile != nil {
		rep.Findings = append(rep.Findings, validateInlineSellerProfile(*inv.SellerProfile)...)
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

	if subtotalFinding != nil {
		rep.Findings = append(rep.Findings, *subtotalFinding)
	}

	// 11. BR-CO-15 warning & BR-CO-16-DRIFT blocking check
	knownRates := collectKnownRatesBps(inv)
	rateByTaxRateID := collectRateByTaxRateID(inv, knownRates)
	drift, isInclDrift, totalDrift := detectRoundingDriftDetailed(inv, knownRates, rateByTaxRateID)
	rep.RoundingDriftCt = drift
	if drift != 0 {
		msg := fmt.Sprintf("Detected %+d cent tax-inclusive rounding drift reconciled automatically via 4-decimal BT-146.", drift)
		if !isInclDrift {
			msg = fmt.Sprintf("Detected %+d cent tax-exclusive rounding drift (XML category VAT vs Stripe tax/total) reconciled via BT-114.", drift)
		}
		rep.Findings = append(rep.Findings, Finding{
			RuleID:   "BR-CO-15",
			Term:     "BT-110/BT-112",
			Severity: SeverityWarning,
			Field:    "tax",
			Message:  msg,
		})
	}
	if totalDrift != 0 {
		maxRoundingMinor := int64(5)
		if n := int64(len(inv.Lines.Data)) * 2; n > maxRoundingMinor {
			maxRoundingMinor = n
		}
		maxRoundingCents := maxRoundingMinor
		if exp, ok := CurrencyStripeExponent(inv.Currency); ok && exp == 0 {
			maxRoundingCents = maxRoundingMinor * 100
		}
		absTotalDrift := totalDrift
		if absTotalDrift < 0 {
			absTotalDrift = -absTotalDrift
		}
		if absTotalDrift > maxRoundingCents {
			rep.Findings = append(rep.Findings, Finding{
				RuleID:   "BR-CO-16-DRIFT",
				Term:     "BT-114",
				Severity: SeverityError,
				Field:    "total",
				Message:  fmt.Sprintf("Reconciled total differs from Stripe total (%d cents) by %+d cent(s), exceeding BT-114 rounding tolerance (%d cents).", inv.Total, totalDrift, maxRoundingCents),
			})
		}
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

	// 14. BT-48 / BR-AE-02 / BR-G-02 / BR-IC-02 / BR-VAT-ZERO / BR-O-MIX
	buyerVAT, buyerRegID, custMetaOnlyVAT := resolveBuyerVATDetailed(inv, cust)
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
	explicitDeliveryCountry := ""
	if inv.ShippingDetails != nil && inv.ShippingDetails.Address != nil {
		explicitDeliveryCountry = strings.ToUpper(strings.TrimSpace(inv.ShippingDetails.Address.Country))
	}
	if explicitDeliveryCountry == "" && inv.CustomerShipping != nil && inv.CustomerShipping.Address != nil {
		explicitDeliveryCountry = strings.ToUpper(strings.TrimSpace(inv.CustomerShipping.Address.Country))
	}
	if explicitDeliveryCountry == "" && inv.Metadata != nil {
		explicitDeliveryCountry = strings.ToUpper(strings.TrimSpace(inv.Metadata["zh_delivery_country"]))
	}
	if explicitDeliveryCountry != "" && !IsValidISO3166(explicitDeliveryCountry) {
		rep.Findings = append(rep.Findings, Finding{
			RuleID:   "BR-IC-12",
			Term:     "BT-80",
			Severity: SeverityError,
			Field:    "shipping_details.address.country",
			Message:  fmt.Sprintf("Invalid 2-letter ISO-3166-1 alpha-2 delivery country code %q (BT-80).", explicitDeliveryCountry),
		})
	}
	emittedBRAE02Buyer := false
	emittedBRAE02Seller := false
	emittedBRG02 := false
	emittedBRIC02Buyer := false
	emittedBRIC02Seller := false
	emittedBRIC12 := false
	emittedBRVATZero := false

	if len(inv.Lines.Data) > 0 {
		defaultBps := resolveInvoiceDefaultRateBps(inv, knownRates, rateByTaxRateID)
		seenCats := map[string]bool{}
		hasSellerIdentity := inv.SellerProfile != nil && (strings.TrimSpace(inv.SellerProfile.Street) != "" ||
			strings.TrimSpace(inv.SellerProfile.City) != "" || strings.TrimSpace(inv.SellerProfile.PostalCode) != "" ||
			strings.TrimSpace(inv.SellerProfile.VATID) != "" || strings.TrimSpace(inv.SellerProfile.TaxNumber) != "")
		sellerVAT := ""
		if inv.SellerProfile != nil {
			sellerVAT = strings.TrimSpace(inv.SellerProfile.VATID)
		}
		for _, line := range inv.Lines.Data {
			rateBps := resolveInvoiceLineRateBps(&line, defaultBps, knownRates, rateByTaxRateID)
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
					if !emittedBRAE02Buyer {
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
						emittedBRAE02Buyer = true
					}
				case "BR-VAT-ZERO":
					if !emittedBRVATZero {
						rep.Findings = append(rep.Findings, *zeroRule)
						emittedBRVATZero = true
					}
				default:
					rep.Findings = append(rep.Findings, *zeroRule)
				}
				continue
			}
			switch cat {
			case "AE":
				if hasSellerIdentity && sellerVAT == "" && !emittedBRAE02Seller {
					rep.Findings = append(rep.Findings, Finding{
						RuleID:   "BR-AE-02",
						Term:     "BT-31",
						Severity: SeverityError,
						Field:    "seller_profile.seller_vat_id",
						Message:  "Reverse charge (AE) requires a Seller VAT ID (BT-31); seller_tax_number alone is insufficient.",
					})
					emittedBRAE02Seller = true
				}
				if buyerVAT == "" && buyerRegID == "" && !emittedBRAE02Buyer {
					msg := "Reverse charge (AE) requires a Buyer VAT ID (BT-48) or legal registration ID (BT-47)."
					suggested := "FR123456789"
					if len(buyerCountry) == 2 {
						suggested = buyerCountry + "123456789"
					}
					if custMetaOnlyVAT != "" {
						msg = fmt.Sprintf("Buyer EU VAT ID %q found in customer.metadata, which Stripe does not copy onto webhooks — run zughook-link tag --vat-id.", custMetaOnlyVAT)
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
					emittedBRAE02Buyer = true
				}
			case "G":
				if hasSellerIdentity && sellerVAT == "" && !emittedBRG02 {
					rep.Findings = append(rep.Findings, Finding{
						RuleID:   "BR-G-02",
						Term:     "BT-31",
						Severity: SeverityError,
						Field:    "seller_profile.seller_vat_id",
						Message:  "Export outside the EU (category G) requires a Seller VAT ID (BT-31); seller_tax_number alone is insufficient.",
					})
					emittedBRG02 = true
				}
			case "K":
				if hasSellerIdentity && sellerVAT == "" && !emittedBRIC02Seller {
					rep.Findings = append(rep.Findings, Finding{
						RuleID:   "BR-IC-02",
						Term:     "BT-31",
						Severity: SeverityError,
						Field:    "seller_profile.seller_vat_id",
						Message:  "Intra-community supply (category K) requires a Seller VAT ID (BT-31).",
					})
					emittedBRIC02Seller = true
				}
				if buyerVAT == "" && !emittedBRIC02Buyer {
					msg := "Intra-community supply (category K) requires a Buyer EU VAT ID (BT-48)."
					suggested := "DE123456789"
					if len(buyerCountry) == 2 {
						suggested = buyerCountry + "123456789"
					}
					if custMetaOnlyVAT != "" {
						msg = fmt.Sprintf("Buyer EU VAT ID %q found in customer.metadata, which Stripe does not copy onto webhooks — run zughook-link tag --vat-id.", custMetaOnlyVAT)
						suggested = custMetaOnlyVAT
					}
					rep.Findings = append(rep.Findings, Finding{
						RuleID:     "BR-IC-02",
						Term:       "BT-48",
						Severity:   SeverityError,
						Field:      "customer_tax_ids",
						Message:    msg,
						FixCommand: fmt.Sprintf(`zughook-link tag --customer %s --vat-id %s`, cusArg, shellQuotePOSIX(suggested)),
					})
					emittedBRIC02Buyer = true
				}
				dc := explicitDeliveryCountry
				if dc == "" {
					dc = buyerCountry
				}
				if !IsValidISO3166(dc) && !emittedBRIC12 {
					rep.Findings = append(rep.Findings, Finding{
						RuleID:   "BR-IC-12",
						Term:     "BT-80",
						Severity: SeverityError,
						Field:    "shipping_details.address.country",
						Message:  "Intra-community supply (category K) requires a valid Deliver-to country code (BT-80).",
					})
					emittedBRIC12 = true
				}
			}
		}
		if seenCats["O"] && len(seenCats) > 1 {
			rep.Findings = append(rep.Findings, Finding{
				RuleID:   "BR-O-MIX",
				Severity: SeverityError,
				Field:    "lines.data",
				Message:  "VAT category O (Not subject to VAT) cannot be mixed with other VAT categories (S/AE/E/G/K/Z) on the same invoice (BR-O-11..14).",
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

// ValidateSellerProfile checks all required SellerProfile fields plus IBAN, BIC, VAT, and Timezone formats.
func ValidateSellerProfile(s SellerProfile) []Finding {
	return validateSellerProfileImpl(s, true)
}

func validateInlineSellerProfile(s SellerProfile) []Finding {
	hasEntity := strings.TrimSpace(s.Street) != "" ||
		strings.TrimSpace(s.City) != "" ||
		strings.TrimSpace(s.PostalCode) != ""
	return validateSellerProfileImpl(s, hasEntity)
}

func validateSellerProfileImpl(s SellerProfile, requireEntity bool) []Finding {
	var findings []Finding
	if requireEntity {
		if strings.TrimSpace(s.LegalName) == "" {
			findings = append(findings, Finding{RuleID: "BR-06", Term: "BT-27", Severity: SeverityError, Field: "seller_profile.legal_name", Message: "Missing seller legal name (BT-27)."})
		}
		if strings.TrimSpace(s.Street) == "" {
			findings = append(findings, Finding{RuleID: "BR-DE-8", Term: "BT-35", Severity: SeverityError, Field: "seller_profile.street", Message: "Missing seller street address (BT-35)."})
		}
		if strings.TrimSpace(s.City) == "" {
			findings = append(findings, Finding{RuleID: "BR-DE-8", Term: "BT-37", Severity: SeverityError, Field: "seller_profile.city", Message: "Missing seller city (BT-37)."})
		}
		if strings.TrimSpace(s.PostalCode) == "" {
			findings = append(findings, Finding{RuleID: "BR-DE-8", Term: "BT-38", Severity: SeverityError, Field: "seller_profile.postal_code", Message: "Missing seller postal code (BT-38)."})
		}
		if !IsValidISO3166(s.Country) {
			findings = append(findings, Finding{RuleID: "BR-09", Term: "BT-40", Severity: SeverityError, Field: "seller_profile.country", Message: "Seller country must be a valid 2-letter ISO-3166-1 alpha-2 code (BT-40)."})
		}
		if strings.TrimSpace(s.VATID) == "" && strings.TrimSpace(s.TaxNumber) == "" {
			findings = append(findings, Finding{RuleID: "BR-CO-09", Term: "BT-31/BT-32", Severity: SeverityError, Field: "seller_profile.seller_vat_id", Message: "Seller requires seller_vat_id (BT-31) or seller_tax_number (BT-32)."})
		}
	} else if c := strings.TrimSpace(s.Country); c != "" && !IsValidISO3166(c) {
		findings = append(findings, Finding{RuleID: "BR-09", Term: "BT-40", Severity: SeverityError, Field: "seller_profile.country", Message: "Seller country must be a valid 2-letter ISO-3166-1 alpha-2 code (BT-40)."})
	}
	if strings.TrimSpace(s.ContactName) == "" || strings.TrimSpace(s.Phone) == "" || strings.TrimSpace(s.Email) == "" {
		findings = append(findings, Finding{RuleID: "BR-DE-2", Term: "BG-6", Severity: SeverityError, Field: "seller_profile", Message: "Missing mandatory Seller Contact fields (seller_contact_name, seller_phone, seller_email)."})
	}
	if p := strings.TrimSpace(s.Phone); p != "" && !IsValidContactPhone(p) {
		findings = append(findings, Finding{RuleID: "BR-DE-27", Term: "BT-42", Severity: SeverityError, Field: "seller_profile.seller_phone", Message: "Seller contact phone must contain at least 3 digits (BR-DE-27)."})
	}
	if em := strings.TrimSpace(s.Email); em != "" && !IsValidEmail(em) {
		findings = append(findings, Finding{RuleID: "BR-DE-28", Term: "BT-43", Severity: SeverityError, Field: "seller_profile.seller_email", Message: "Seller contact email must be a single valid email address (BR-DE-28)."})
	}
	if ib := strings.TrimSpace(s.IBAN); ib != "" {
		if err := ValidateIBAN(ib); err != nil {
			findings = append(findings, Finding{RuleID: "BR-DE-19", Term: "BT-84", Severity: SeverityError, Field: "seller_profile.seller_iban", Message: err.Error()})
		}
	}
	if v := strings.TrimSpace(s.VATID); v != "" {
		if err := ValidateVATID(v); err != nil {
			findings = append(findings, Finding{RuleID: "BT-31", Term: "BT-31", Severity: SeverityError, Field: "seller_profile.seller_vat_id", Message: err.Error()})
		}
	}
	if b := strings.TrimSpace(s.BIC); b != "" {
		if err := ValidateBIC(b); err != nil {
			findings = append(findings, Finding{RuleID: "BT-86", Term: "BT-86", Severity: SeverityError, Field: "seller_profile.seller_bic", Message: err.Error()})
		}
	}
	if tz := strings.TrimSpace(s.Timezone); tz != "" {
		if _, err := time.LoadLocation(tz); err != nil {
			findings = append(findings, Finding{RuleID: "TIMEZONE", Severity: SeverityError, Field: "seller_profile.timezone", Message: fmt.Sprintf("Unknown IANA timezone %q", tz)})
		}
	}
	return findings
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

func resolveBuyerVATDetailed(inv *StripeInvoice, cust *expandedCustomer) (euVAT, regID, custMetaOnly string) {
	var firstInvalidEUVAT string
	for _, tid := range inv.CustomerTaxIDs {
		v := strings.TrimSpace(tid.Value)
		if v == "" {
			continue
		}
		if strings.EqualFold(strings.TrimSpace(tid.Type), "eu_vat") {
			norm := strings.ToUpper(strings.ReplaceAll(v, " ", ""))
			if ValidateVATID(norm) == nil {
				if euVAT == "" {
					euVAT = norm
				}
			} else if firstInvalidEUVAT == "" {
				firstInvalidEUVAT = norm
			}
		} else if regID == "" {
			regID = v
		}
	}
	if euVAT == "" {
		euVAT = firstInvalidEUVAT
	}
	if euVAT != "" {
		return euVAT, regID, ""
	}
	if inv.Metadata != nil {
		if v := strings.TrimSpace(inv.Metadata["zh_vat_id"]); v != "" {
			return strings.ToUpper(strings.ReplaceAll(v, " ", "")), regID, ""
		}
	}
	if cust != nil && cust.Metadata != nil {
		if v := strings.TrimSpace(cust.Metadata["zh_vat_id"]); v != "" {
			return "", regID, strings.ToUpper(strings.ReplaceAll(v, " ", ""))
		}
	}
	return "", regID, ""
}

func collectKnownRatesBps(inv *StripeInvoice) []int64 {
	seen := map[int64]bool{}
	var out []int64
	add := func(bps int64) {
		if bps >= 0 && !seen[bps] {
			seen[bps] = true
			out = append(out, bps)
		}
	}
	for _, ta := range inv.TotalTaxAmounts {
		if ta.TaxRate.Expanded != nil {
			add(int64(math.Round(ta.TaxRate.Expanded.Percentage * 100)))
		}
	}
	for _, l := range inv.Lines.Data {
		for _, tr := range l.TaxRates {
			add(int64(math.Round(tr.Percentage * 100)))
		}
		for _, ta := range l.TaxAmounts {
			if ta.TaxRate.Expanded != nil {
				add(int64(math.Round(ta.TaxRate.Expanded.Percentage * 100)))
			}
		}
	}
	out = append(out, standardVATRatesBps...)
	return out
}

func collectRateByTaxRateID(inv *StripeInvoice, known []int64) map[string]int64 {
	out := map[string]int64{}
	bestScore := map[string]int64{}
	recordTA := func(ta TaxAmount, bonus int64) {
		id := strings.TrimSpace(ta.TaxRate.ID)
		if id == "" {
			return
		}
		if ta.TaxRate.Expanded != nil {
			out[id] = int64(math.Round(ta.TaxRate.Expanded.Percentage * 100))
			bestScore[id] = math.MaxInt64
			return
		}
		if ta.TaxableAmount == nil {
			return
		}
		base := *ta.TaxableAmount
		if base < 0 {
			base = -base
		}
		if base == 0 {
			return
		}
		if ta.Amount == 0 && base < 100 && bestScore[id] > 0 {
			return
		}
		score := base + bonus
		if score <= bestScore[id] {
			return
		}
		if bps, ok := deriveRateBps(ta.Amount, ta.TaxableAmount, ta.Inclusive, known); ok {
			out[id] = bps
			bestScore[id] = score
		}
	}
	for _, ta := range inv.TotalTaxAmounts {
		recordTA(ta, 1<<30)
	}
	for _, l := range inv.Lines.Data {
		for _, tr := range l.TaxRates {
			if id := strings.TrimSpace(tr.ID); id != "" {
				out[id] = int64(math.Round(tr.Percentage * 100))
				bestScore[id] = math.MaxInt64
			}
		}
		for _, ta := range l.TaxAmounts {
			recordTA(ta, 0)
		}
	}
	return out
}

func isZeroTaxabilityReason(reason string) bool {
	switch strings.ToLower(strings.TrimSpace(reason)) {
	case "reverse_charge", "not_subject_to_tax", "excluded_territory", "not_collecting",
		"portion_not_subject_to_tax", "zero_rated", "customer_exempt", "product_exempt":
		return true
	default:
		return false
	}
}

func snapRateForTax(cand, absAmt, base int64, known []int64) (int64, bool) {
	for _, k := range known {
		if cand == k || cand == k-1 || cand == k+1 {
			return k, true
		}
	}
	if base < 100 {
		return cand, false
	}
	bestK := int64(0)
	bestDiff := int64(51)
	found := false
	for _, k := range known {
		diff := cand - k
		if diff < 0 {
			diff = -diff
		}
		if diff > 50 || diff >= bestDiff {
			continue
		}
		if roundDivHalfUp(base*k, 10000) == absAmt {
			bestK = k
			bestDiff = diff
			found = true
		}
	}
	if found {
		return bestK, true
	}
	return cand, false
}

func deriveRateBps(amount int64, taxableAmount *int64, inclusive bool, known []int64) (int64, bool) {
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
	if base == 0 {
		return 0, false
	}
	if absAmt == 0 {
		return 0, true
	}
	cand := roundDivHalfUp(absAmt*10000, base)
	if !inclusive {
		snapped, _ := snapRateForTax(cand, absAmt, base, known)
		return snapped, true
	}
	if s, ok := snapRateForTax(cand, absAmt, base, known); ok {
		return s, true
	}
	if base > absAmt {
		grossNetBase := base - absAmt
		cand2 := roundDivHalfUp(absAmt*10000, grossNetBase)
		if s, ok := snapRateForTax(cand2, absAmt, grossNetBase, known); ok {
			return s, true
		}
	}
	return cand, true
}

func resolveInvoiceDefaultRateBps(inv *StripeInvoice, known []int64, rateByTaxRateID map[string]int64) int64 {
	for _, ta := range inv.TotalTaxAmounts {
		if ta.TaxRate.Expanded != nil && ta.TaxRate.Expanded.Percentage > 0 {
			return int64(math.Round(ta.TaxRate.Expanded.Percentage * 100))
		}
		if id := strings.TrimSpace(ta.TaxRate.ID); id != "" && rateByTaxRateID != nil {
			if r, ok := rateByTaxRateID[id]; ok && r > 0 {
				return r
			}
		}
		if d, ok := deriveRateBps(ta.Amount, ta.TaxableAmount, ta.Inclusive, known); ok && d > 0 {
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
			if id := strings.TrimSpace(ta.TaxRate.ID); id != "" && rateByTaxRateID != nil {
				if r, ok := rateByTaxRateID[id]; ok && r > 0 {
					return r
				}
			}
			if d, ok := deriveRateBps(ta.Amount, ta.TaxableAmount, ta.Inclusive, known); ok && d > 0 {
				return d
			}
		}
	}
	return 0
}

func resolveInvoiceLineRateBps(l *InvoiceLine, defaultBps int64, known []int64, rateByTaxRateID map[string]int64) int64 {
	for _, tr := range l.TaxRates {
		return int64(math.Round(tr.Percentage * 100))
	}
	for _, ta := range l.TaxAmounts {
		if ta.TaxRate.Expanded != nil {
			return int64(math.Round(ta.TaxRate.Expanded.Percentage * 100))
		}
		if ta.Amount == 0 && isZeroTaxabilityReason(ta.TaxabilityReason) {
			return 0
		}
		if id := strings.TrimSpace(ta.TaxRate.ID); id != "" && rateByTaxRateID != nil {
			if r, ok := rateByTaxRateID[id]; ok {
				return r
			}
		}
		if d, ok := deriveRateBps(ta.Amount, ta.TaxableAmount, ta.Inclusive, known); ok {
			return d
		}
	}
	return defaultBps
}

func classifyZeroLine(inv *StripeInvoice, line *InvoiceLine, sellerCountry, buyerCountry, buyerVAT, custMetaOnlyVAT string) (string, *Finding) {
	if inv.Metadata != nil {
		switch strings.ToUpper(strings.TrimSpace(inv.Metadata["zh_tax_category"])) {
		case "O", "AE", "E", "G", "K", "Z":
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
		Message:  "Cannot determine zero-rate VAT legal basis; enable seller Kleinunternehmer or set metadata[zh_tax_category] (O, AE, E, G, K, or Z).",
	}
}

// detectRoundingDrift checks whether Stripe's invoice.tax differs from category-level round(taxableBasis * rate).
func detectRoundingDrift(inv *StripeInvoice) int64 {
	known := collectKnownRatesBps(inv)
	rateMap := collectRateByTaxRateID(inv, known)
	drift, _, _ := detectRoundingDriftDetailed(inv, known, rateMap)
	return drift
}

func detectRoundingDriftDetailed(inv *StripeInvoice, known []int64, rateByTaxRateID map[string]int64) (int64, bool, int64) {
	if inv == nil || len(inv.Lines.Data) == 0 {
		return 0, false, 0
	}
	hasAnyLineTaxInfo := false
	for _, l := range inv.Lines.Data {
		if len(l.TaxAmounts) > 0 || len(l.TaxRates) > 0 {
			hasAnyLineTaxInfo = true
			break
		}
	}
	if len(inv.TotalTaxAmounts) == 0 && inv.Tax == nil && !hasAnyLineTaxInfo {
		return 0, false, 0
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
		} else if id := strings.TrimSpace(ta.TaxRate.ID); id != "" && rateByTaxRateID != nil && rateByTaxRateID[id] > 0 {
			r = rateByTaxRateID[id]
		} else if d, ok := deriveRateBps(ta.Amount, ta.TaxableAmount, ta.Inclusive, known); ok && d > 0 {
			r = d
		}
		if r > 0 && defaultRateBps == 0 {
			defaultRateBps = r
		}
	}
	if defaultRateBps == 0 {
		defaultRateBps = resolveInvoiceDefaultRateBps(inv, known, rateByTaxRateID)
	}
	for _, l := range inv.Lines.Data {
		if l.Price != nil && l.Price.TaxBehavior == "inclusive" {
			totalInclusive = true
		}
		for _, tr := range l.TaxRates {
			if tr.Inclusive {
				totalInclusive = true
			}
		}
		for _, ta := range l.TaxAmounts {
			if ta.Inclusive {
				totalInclusive = true
			}
		}
	}

	netByRate := map[int64]int64{}
	grossByRate := map[int64]int64{}
	rateInclusive := map[int64]bool{}
	allLinesHadExTax := len(inv.Lines.Data) > 0
	var totalGross int64
	var lineTaxSum int64
	hasLineTax := false
	anyLineDiscount := false
	anyPositiveRate := defaultRateBps > 0

	for _, l := range inv.Lines.Data {
		if l.AmountExTax == nil {
			allLinesHadExTax = false
		}
		lineRate := defaultRateBps
		if len(l.TaxRates) > 0 {
			lineRate = int64(math.Round(l.TaxRates[0].Percentage * 100))
		} else if len(l.TaxAmounts) > 0 {
			ta := l.TaxAmounts[0]
			if ta.TaxRate.Expanded != nil {
				lineRate = int64(math.Round(ta.TaxRate.Expanded.Percentage * 100))
			} else if ta.Amount == 0 && isZeroTaxabilityReason(ta.TaxabilityReason) {
				lineRate = 0
			} else if id := strings.TrimSpace(ta.TaxRate.ID); id != "" && rateByTaxRateID != nil {
				if r, ok := rateByTaxRateID[id]; ok {
					lineRate = r
				} else if d, ok := deriveRateBps(ta.Amount, ta.TaxableAmount, ta.Inclusive, known); ok {
					lineRate = d
				}
			} else if d, ok := deriveRateBps(ta.Amount, ta.TaxableAmount, ta.Inclusive, known); ok {
				lineRate = d
			}
		}
		if lineRate > 0 {
			anyPositiveRate = true
		}

		lineIncl := totalInclusive
		if l.Price != nil {
			switch l.Price.TaxBehavior {
			case "inclusive":
				lineIncl = true
			case "exclusive":
				lineIncl = false
			}
		} else if len(l.TaxRates) > 0 {
			lineIncl = l.TaxRates[0].Inclusive
		} else if len(l.TaxAmounts) > 0 {
			lineIncl = l.TaxAmounts[0].Inclusive
		}
		if lineIncl {
			rateInclusive[lineRate] = true
		}

		var lineDiscRaw int64
		if len(l.Discounts) > 0 {
			anyLineDiscount = true
			for _, da := range l.Discounts {
				lineDiscRaw += da.Amount
			}
		}
		var lTaxSum, lTaxableSum int64
		hasLTaxable := false
		for _, ta := range l.TaxAmounts {
			hasLineTax = true
			lineTaxSum += ta.Amount
			lTaxSum += ta.Amount
			if ta.TaxableAmount != nil {
				lTaxableSum += *ta.TaxableAmount
				hasLTaxable = true
			}
		}

		var lineNet int64
		if l.AmountExTax != nil {
			exTax := *l.AmountExTax
			alreadyPostDiscount := false
			if lineDiscRaw != 0 {
				if (!lineIncl || lineRate == 0) && exTax == l.Amount-lineDiscRaw {
					alreadyPostDiscount = true
				} else if lineIncl && lineRate > 0 {
					absTaxDiff := exTax - (l.Amount - lineDiscRaw - lTaxSum)
					if absTaxDiff < 0 {
						absTaxDiff = -absTaxDiff
					}
					if (lTaxSum != 0 && absTaxDiff <= 1) || (hasLTaxable && exTax == lTaxableSum) {
						alreadyPostDiscount = true
					}
				}
			}
			if alreadyPostDiscount {
				if lineIncl && lineRate > 0 {
					lineNet = roundDivHalfUp(l.Amount*10000, 10000+lineRate)
				} else {
					lineNet = l.Amount
				}
			} else {
				lineNet = exTax
			}
		} else if !lineIncl || lineRate == 0 {
			lineNet = l.Amount
		} else {
			lineNet = roundDivHalfUp(l.Amount*10000, 10000+lineRate)
		}

		netByRate[lineRate] += lineNet
		if lineDiscRaw != 0 {
			if lineIncl && lineRate > 0 {
				netByRate[lineRate] -= roundDivHalfUp(lineDiscRaw*10000, 10000+lineRate)
			} else {
				netByRate[lineRate] -= lineDiscRaw
			}
		}
		if l.Amount > 0 {
			grossByRate[lineRate] += l.Amount
			totalGross += l.Amount
		}
	}

	if !anyLineDiscount && len(inv.TotalDiscountAmounts) > 0 {
		var discGross int64
		for _, d := range inv.TotalDiscountAmounts {
			discGross += d.Amount
		}
		if discGross > 0 && allLinesHadExTax {
			var sumTaxable, sumLineNet int64
			hasTaxable := false
			for _, ta := range inv.TotalTaxAmounts {
				if ta.TaxableAmount != nil {
					sumTaxable += *ta.TaxableAmount
					hasTaxable = true
				}
			}
			for _, n := range netByRate {
				sumLineNet += n
			}
			allowCheck := discGross
			if totalInclusive && defaultRateBps > 0 {
				allowCheck = roundDivHalfUp(discGross*10000, 10000+defaultRateBps)
			}
			diffTaxable := sumLineNet - sumTaxable
			if diffTaxable < 0 {
				diffTaxable = -diffTaxable
			}
			if hasTaxable && allowCheck > 2 && diffTaxable <= 2 {
				netByRate = map[int64]int64{}
				for _, l := range inv.Lines.Data {
					lr := resolveInvoiceLineRateBps(&l, defaultRateBps, known, rateByTaxRateID)
					incl := totalInclusive
					if l.Price != nil {
						switch l.Price.TaxBehavior {
						case "inclusive":
							incl = true
						case "exclusive":
							incl = false
						}
					} else if len(l.TaxRates) > 0 {
						incl = l.TaxRates[0].Inclusive
					} else if len(l.TaxAmounts) > 0 {
						incl = l.TaxAmounts[0].Inclusive
					}
					preNet := l.Amount
					if incl && lr > 0 {
						preNet = roundDivHalfUp(l.Amount*10000, 10000+lr)
					}
					netByRate[lr] += preNet
				}
			}
		}
		if len(netByRate) <= 1 {
			r := defaultRateBps
			for k := range netByRate {
				r = k
			}
			for _, d := range inv.TotalDiscountAmounts {
				if rateInclusive[r] && r > 0 {
					netByRate[r] -= roundDivHalfUp(d.Amount*10000, 10000+r)
				} else {
					netByRate[r] -= d.Amount
				}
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
				if rateInclusive[r] && r > 0 {
					netByRate[r] -= roundDivHalfUp(share*10000, 10000+r)
				} else {
					netByRate[r] -= share
				}
			}
			if rateInclusive[maxRate] && maxRate > 0 {
				netByRate[maxRate] -= roundDivHalfUp(rem*10000, 10000+maxRate)
			} else {
				netByRate[maxRate] -= rem
			}
		}
	}

	stripeTax := int64(0)
	if inv.Tax != nil {
		stripeTax = *inv.Tax
	} else if len(inv.TotalTaxAmounts) > 0 {
		for _, ta := range inv.TotalTaxAmounts {
			stripeTax += ta.Amount
		}
	} else if hasLineTax {
		stripeTax = lineTaxSum
	}
	if !anyPositiveRate && stripeTax == 0 && (!hasLineTax || lineTaxSum == 0) && inv.Total == 0 {
		return 0, totalInclusive, 0
	}

	var netSum, expectedTax int64
	for r, n := range netByRate {
		netSum += n
		if r > 0 {
			expectedTax += roundDivHalfUp(n*r, 10000)
		}
	}
	var totalDrift int64
	if inv.Total != 0 {
		totalDrift = (netSum + expectedTax) - inv.Total
	}
	if !totalInclusive {
		if expectedTax != stripeTax {
			return expectedTax - stripeTax, false, totalDrift
		}
		if hasLineTax && expectedTax != lineTaxSum {
			return expectedTax - lineTaxSum, false, totalDrift
		}
		if totalDrift != 0 {
			return totalDrift, false, totalDrift
		}
		return 0, false, 0
	}
	if inv.Total == 0 && netSum != 0 {
		if expectedTax != stripeTax {
			return expectedTax - stripeTax, true, 0
		}
		return 0, true, 0
	}
	if expectedTax != stripeTax {
		return expectedTax - stripeTax, true, totalDrift
	}
	if expectedTax == stripeTax && netSum+expectedTax == inv.Total {
		return 0, true, 0
	}
	return (netSum + expectedTax) - inv.Total, true, totalDrift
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

package scrub

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"regexp"
	"strings"

	"github.com/dnoe/zughook-link/internal/lint"
)

var (
	stripeIDRe     = regexp.MustCompile(`\b(?:cus|in|sub|pi|ch|il|si|di|txr|price|prod|pm|py|inpay|txi|cn|ii|mandate|acct|card|ba|src|txn|seti|evt|cs|cnli|promo|re|tr|po|tax|inrtem)_[A-Za-z0-9_]+`)
	leitweg3PartRe = regexp.MustCompile(`^\d{2,12}-[0-9A-Za-z]{1,30}-\d{2}$`)
	leitweg2PartRe = regexp.MustCompile(`^\d{2,12}-\d{2}$`)
	isoDateRe      = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
	isoCountryRe   = regexp.MustCompile(`^[A-Z]{2}$`)
	vatShapeRe     = regexp.MustCompile(`^[A-Z]{2}[0-9A-Z+*]{2,14}$`)
	einShapeRe     = regexp.MustCompile(`^\d{2}-\d{7}$`)

	stripeEnumLiterals = map[string]bool{
		"price_details": true,
		"card_present":  true,
		"in_progress":   true,
	}
)

// ScrubJSON deterministically replaces customer PII and Stripe object IDs in Stripe Invoice JSON
// while preserving every monetary integer cent value, tax rate, quantity, currency, and Unix timestamp.
func ScrubJSON(raw []byte) ([]byte, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var doc any
	if err := dec.Decode(&doc); err != nil {
		return nil, fmt.Errorf("decode json for scrub: %w", err)
	}
	var trailing any
	if err := dec.Decode(&trailing); err != io.EOF {
		return nil, fmt.Errorf("decode json for scrub: unexpected trailing data")
	}
	doc = scrubValue("", doc)
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(doc); err != nil {
		return nil, fmt.Errorf("encode scrubbed json: %w", err)
	}
	return buf.Bytes(), nil
}

func scrubValue(key string, v any) any {
	switch val := v.(type) {
	case map[string]any:
		for k, child := range val {
			val[k] = scrubField(k, child)
		}
		return val
	case []any:
		for i, item := range val {
			if _, ok := item.(string); ok {
				val[i] = scrubField(key, item)
			} else {
				val[i] = scrubValue(key, item)
			}
		}
		return val
	default:
		return v
	}
}

func scrubField(key string, v any) any {
	lower := strings.ToLower(key)

	switch typed := v.(type) {
	case string:
		if typed == "" {
			return ""
		}
		switch lower {
		case "customer_name", "name", "legal_name", "account_name", "recipient_name", "seller_contact_name", "account_holder_name", "trading_name":
			return deterministicCompany(typed)
		case "customer_email", "email", "seller_email":
			return scrubEmail(typed)
		case "customer_phone", "phone", "seller_phone":
			return scrubPhone(typed)
		case "line1", "street":
			return "Musterstraße 1"
		case "line2", "address_line2":
			return ""
		case "city":
			return "Berlin"
		case "postal_code":
			return "10115"
		case "state":
			return "BE"
		case "number":
			return "INV-SCRUBBED-" + strings.ToUpper(shortHash(typed)[:6])
		case "footer", "memo", "statement_descriptor", "statement_descriptor_suffix", "description", "receipt_number":
			return "redacted_" + shortHash(typed)
		case "ip_address", "ip":
			return "192.0.2.1"
		case "bank_code", "branch_code":
			return "00000000"
		case "last4":
			return "0000"
		case "fingerprint":
			return "fp_scrubbed_" + shortHash(typed)
		case "account_number":
			return "000123456789"
		case "routing_number":
			return "110000000"
		case "cardholder_name":
			return deterministicCompany(typed)
		case "mandate":
			if scrubbed := scrubStripeIDs(typed); scrubbed != typed {
				return scrubbed
			}
			return "mandate_scrubbed_" + shortHash(typed)
		case "registration_id":
			return "HRB 10000"
		case "creditor_id":
			return "DE98ZZZ09999999999"
		case "seller_bic", "bic":
			return scrubBIC(typed)
		case "zh_buyer_ref":
			return scrubBuyerRef(typed)
		case "zh_vat_id", "seller_vat_id":
			return maskVATID(typed)
		case "zh_debited_iban", "seller_iban", "iban":
			return scrubIBAN(typed)
		case "seller_tax_number":
			return "12/345/67890"
		case "value":
			// Handles custom_fields or tax_ids entries cleanly.
			if looksLikeVAT(typed) {
				return maskVATID(typed)
			}
			if looksLikeLeitweg(typed) {
				return scrubLeitweg(typed)
			}
			if looksLikeEIN(typed) {
				return "REG-SCRUBBED-01"
			}
			return scrubStripeIDs(typed)
		case "invoice_pdf", "hosted_invoice_url", "receipt_url", "hosted_voucher_url", "hosted_instructions_url":
			return "https://pay.stripe.com/invoice/scrubbed/pdf"
		default:
			out := scrubStripeIDs(typed)
			if strings.Contains(out, "@") && strings.Contains(out, ".") {
				return deterministicEmail(typed)
			}
			return out
		}
	case map[string]any:
		if lower == "metadata" {
			for mk, mv := range typed {
				if s, ok := mv.(string); ok && s != "" {
					switch strings.ToLower(mk) {
					case "zh_buyer_ref":
						typed[mk] = scrubBuyerRef(s)
					case "zh_vat_id":
						typed[mk] = maskVATID(s)
					case "zh_debited_iban":
						typed[mk] = scrubIBAN(s)
					case "zh_delivery_country":
						cc := strings.ToUpper(strings.TrimSpace(s))
						if isoCountryRe.MatchString(cc) {
							typed[mk] = cc
						} else {
							typed[mk] = "invalid-cc"
						}
					case "zh_fx_rate", "zh_fx_source", "zh_tax_category", "zh_exemption_reason":
						typed[mk] = s
					default:
						typed[mk] = "redacted_" + shortHash(s)
					}
				}
			}
			return typed
		}
		if lower == "customer_tax_ids" || lower == "tax_ids" {
			if rawData, hasData := typed["data"].([]any); hasData {
				scrubTaxIDItems(rawData)
			}
			for tk, tv := range typed {
				if strings.ToLower(tk) != "data" {
					typed[tk] = scrubField(tk, tv)
				}
			}
			return typed
		}
		if lower == "customer_address" || lower == "address" {
			for ak, av := range typed {
				if ak == "country" {
					continue // preserve ISO country code for VAT/EN16931 rules
				}
				typed[ak] = scrubField(ak, av)
			}
			return typed
		}
		return scrubValue(key, typed)
	case []any:
		if lower == "custom_fields" {
			for _, item := range typed {
				if m, ok := item.(map[string]any); ok {
					cfName, _ := m["name"].(string)
					lowerCFName := strings.ToLower(strings.TrimSpace(cfName))
					isLeitwegField := lowerCFName == "leitweg-id" || lowerCFName == "leitweg_id" || lowerCFName == "leitweg"
					for ck, cv := range m {
						lck := strings.ToLower(ck)
						if lck == "name" {
							continue // preserve field label ("Leitweg-ID", "PO", "Bestellnummer") for EN 16931 linting
						}
						if lck == "value" {
							if vs, ok := cv.(string); ok && vs != "" {
								if isLeitwegField {
									if looksLikeLeitweg(vs) {
										m[ck] = scrubLeitweg(vs)
									} else {
										m[ck] = "bad-leitweg-scrubbed"
									}
								} else if looksLikeVAT(vs) {
									m[ck] = maskVATID(vs)
								} else if looksLikeLeitweg(vs) {
									m[ck] = scrubLeitweg(vs)
								} else if looksLikeEIN(vs) {
									m[ck] = "REG-SCRUBBED-01"
								} else {
									m[ck] = "PO-SCRUBBED-01"
								}
								continue
							}
						}
						m[ck] = scrubField(ck, cv)
					}
				}
			}
			return typed
		}
		if lower == "customer_tax_ids" || lower == "tax_ids" {
			scrubTaxIDItems(typed)
			return typed
		}
		return scrubValue(key, typed)
	default:
		return v
	}
}

func scrubTaxIDItems(items []any) {
	for _, item := range items {
		m, ok := item.(map[string]any)
		if !ok {
			continue
		}
		for k, v := range m {
			lk := strings.ToLower(k)
			if lk == "value" || lk == "type" || lk == "object" {
				continue
			}
			m[k] = scrubField(k, v)
		}
		valStr, ok := m["value"].(string)
		if !ok || valStr == "" {
			continue
		}
		typStr, _ := m["type"].(string)
		m["value"] = maskTaxIDEntry(typStr, valStr)
	}
}

func maskTaxIDEntry(typ, val string) string {
	if strings.EqualFold(strings.TrimSpace(typ), "eu_vat") || looksLikeVAT(val) {
		return maskVATID(val)
	}
	return "REG-SCRUBBED-01"
}

func scrubStripeIDs(s string) string {
	return stripeIDRe.ReplaceAllStringFunc(s, func(match string) string {
		if stripeEnumLiterals[match] {
			return match
		}
		idx := strings.IndexByte(match, '_')
		if idx < 0 {
			return match
		}
		pfx := match[:idx+1]
		return pfx + "scrubbed_" + shortHash(match)
	})
}

func scrubBuyerRef(orig string) string {
	if looksLikeLeitweg(orig) {
		return scrubLeitweg(orig)
	}
	return "PO-SCRUBBED-01"
}

func scrubLeitweg(orig string) string {
	if lint.ValidateLeitwegID(orig) == nil {
		return "04011000-1234512345-06"
	}
	return "04011000-1234512345-00"
}

func scrubIBAN(orig string) string {
	if lint.ValidateIBAN(orig) == nil {
		return "DE89370400440532013000"
	}
	return "DE00370400440532013000"
}

func scrubBIC(orig string) string {
	if lint.ValidateBIC(orig) == nil {
		return "COBADEFFXXX"
	}
	return "INVALID-BIC"
}

func scrubEmail(orig string) string {
	if lint.IsValidEmail(orig) {
		return deterministicEmail(orig)
	}
	return "invalid-email"
}

func scrubPhone(orig string) string {
	if lint.IsValidContactPhone(orig) {
		return "+49 30 901820"
	}
	return "-"
}

func shortHash(s string) string {
	sum := sha256.Sum256([]byte("zughook-scrub-v1:" + s))
	return hex.EncodeToString(sum[:6])
}

func deterministicCompany(orig string) string {
	return "Musterfirma " + strings.ToUpper(shortHash(orig)[:6]) + " GmbH"
}

func deterministicEmail(orig string) string {
	return "ap+" + shortHash(orig)[:8] + "@example.de"
}

func maskVATID(orig string) string {
	clean := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(orig), " ", ""))
	if lint.ValidateVATID(clean) != nil {
		return "INVALID-VAT"
	}
	if len(clean) >= 2 && clean[0] >= 'A' && clean[0] <= 'Z' && clean[1] >= 'A' && clean[1] <= 'Z' {
		return clean[:2] + "123456789"
	}
	return "DE123456789"
}

func looksLikeVAT(s string) bool {
	clean := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(s), " ", ""))
	if !vatShapeRe.MatchString(clean) {
		return false
	}
	digits := 0
	for i := 0; i < len(clean); i++ {
		if clean[i] >= '0' && clean[i] <= '9' {
			digits++
		}
	}
	return digits >= 4
}

func looksLikeEIN(s string) bool {
	return einShapeRe.MatchString(strings.TrimSpace(s))
}

func looksLikeLeitweg(s string) bool {
	trimmed := strings.TrimSpace(s)
	if trimmed == "" || isoDateRe.MatchString(trimmed) {
		return false
	}
	return leitweg3PartRe.MatchString(trimmed) || leitweg2PartRe.MatchString(trimmed)
}

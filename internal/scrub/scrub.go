package scrub

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
)

var (
	idPrefixes     = []string{"cus_", "in_", "sub_", "pi_", "ch_", "il_", "si_", "di_", "txr_", "price_", "prod_"}
	leitweg3PartRe = regexp.MustCompile(`^\d{2,12}-[0-9A-Za-z]{1,30}-\d{2}$`)
	leitweg2PartRe = regexp.MustCompile(`^\d{2,12}-\d{2}$`)
	isoDateRe      = regexp.MustCompile(`^\d{4}-\d{2}-\d{2}$`)
	vatShapeRe     = regexp.MustCompile(`^[A-Z]{2}[0-9A-Z+*]{2,14}$`)
	einShapeRe     = regexp.MustCompile(`^\d{2}-\d{7}$`)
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
		case "customer_name", "name", "legal_name", "account_name", "recipient_name", "seller_contact_name":
			return deterministicCompany(typed)
		case "customer_email", "email", "seller_email":
			return deterministicEmail(typed)
		case "customer_phone", "phone", "seller_phone":
			return "+49 30 901820"
		case "line1", "street":
			return "Musterstraße 1"
		case "line2":
			return ""
		case "city":
			return "Berlin"
		case "postal_code":
			return "10115"
		case "state":
			return "BE"
		case "zh_buyer_ref":
			return scrubBuyerRef(typed)
		case "zh_vat_id", "seller_vat_id":
			return maskVATID(typed)
		case "zh_debited_iban", "seller_iban", "iban":
			return "DE89370400440532013000"
		case "seller_tax_number":
			return "12/345/67890"
		case "value":
			// Handles custom_fields or tax_ids entries cleanly.
			if looksLikeVAT(typed) {
				return maskVATID(typed)
			}
			if looksLikeLeitweg(typed) {
				return "04011000-1234512345-06"
			}
			if looksLikeEIN(typed) {
				return "REG-SCRUBBED-01"
			}
			return typed
		case "invoice_pdf", "hosted_invoice_url":
			return "https://pay.stripe.com/invoice/scrubbed/pdf"
		default:
			for _, pfx := range idPrefixes {
				if strings.HasPrefix(typed, pfx) {
					return pfx + "scrubbed_" + shortHash(typed)
				}
			}
			if strings.Contains(typed, "@") && strings.Contains(typed, ".") {
				return deterministicEmail(typed)
			}
			return typed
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
						typed[mk] = "DE89370400440532013000"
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
					for ck, cv := range m {
						lck := strings.ToLower(ck)
						if lck == "name" {
							continue // preserve field label ("Leitweg-ID", "PO", "Bestellnummer") for EN 16931 linting
						}
						if lck == "value" {
							if vs, ok := cv.(string); ok && vs != "" {
								if looksLikeVAT(vs) {
									m[ck] = maskVATID(vs)
								} else if looksLikeLeitweg(vs) {
									m[ck] = "04011000-1234512345-06"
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

func scrubBuyerRef(orig string) string {
	if looksLikeLeitweg(orig) {
		return "04011000-1234512345-06"
	}
	return "PO-SCRUBBED-01"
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

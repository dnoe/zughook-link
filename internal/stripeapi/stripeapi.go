package stripeapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/dnoe/zughook-link/internal/lint"
)

const (
	DefaultBaseURL          = "https://api.stripe.com/v1"
	DefaultStripeAPIVersion = "2025-03-31.basil"
)

// Client talks to the Stripe REST API using only the Go standard library.
type Client struct {
	BaseURL    string
	APIKey     string
	APIVersion string
	HTTPClient *http.Client
}

var (
	defaultTransport = func() *http.Transport {
		t := http.DefaultTransport.(*http.Transport).Clone()
		t.MaxIdleConns = 64
		t.MaxIdleConnsPerHost = 16
		t.IdleConnTimeout = 90 * time.Second
		return t
	}()
	defaultHTTPClient = &http.Client{
		Timeout:   15 * time.Second,
		Transport: defaultTransport,
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 10 {
				return fmt.Errorf("stopped after 10 redirects")
			}
			prev := via[len(via)-1].URL
			if strings.EqualFold(prev.Scheme, "https") && strings.EqualFold(req.URL.Scheme, "http") {
				return fmt.Errorf("refusing redirect downgrade from https to http: %s", req.URL.Redacted())
			}
			if !strings.EqualFold(prev.Host, req.URL.Host) {
				return fmt.Errorf("refusing cross-host redirect from %s to %s", prev.Host, req.URL.Host)
			}
			return nil
		},
	}
)

func validateBaseURL(raw string) error {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return fmt.Errorf("invalid stripe api url %q: %w", raw, err)
	}
	if strings.EqualFold(u.Scheme, "https") {
		return nil
	}
	if strings.EqualFold(u.Scheme, "http") {
		host := u.Hostname()
		if strings.EqualFold(host, "localhost") {
			return nil
		}
		if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() {
			return nil
		}
		return fmt.Errorf("refusing non-HTTPS stripe api url %q for non-loopback host", raw)
	}
	return fmt.Errorf("unsupported stripe api url scheme %q (expected https)", u.Scheme)
}

// NewClient constructs a Stripe API client pinned to a known API version.
func NewClient(apiKey string) *Client {
	return &Client{
		BaseURL:    DefaultBaseURL,
		APIKey:     strings.TrimSpace(apiKey),
		APIVersion: DefaultStripeAPIVersion,
		HTTPClient: defaultHTTPClient,
	}
}

func (c *Client) base() string {
	if strings.TrimSpace(c.BaseURL) != "" {
		return strings.TrimRight(c.BaseURL, "/")
	}
	return DefaultBaseURL
}

func (c *Client) httpClient() *http.Client {
	if c.HTTPClient != nil {
		return c.HTTPClient
	}
	return defaultHTTPClient
}

func (c *Client) setHeaders(req *http.Request) {
	req.Header.Set("Authorization", "Bearer "+c.APIKey)
	if strings.TrimSpace(c.APIVersion) != "" {
		req.Header.Set("Stripe-Version", strings.TrimSpace(c.APIVersion))
	}
}

func parseStripeErr(status int, body []byte) error {
	var errObj struct {
		Error struct {
			Message string `json:"message"`
		} `json:"error"`
	}
	if json.Unmarshal(body, &errObj) == nil && errObj.Error.Message != "" {
		return fmt.Errorf("stripe api %d: %s", status, errObj.Error.Message)
	}
	return fmt.Errorf("stripe api %d: %s", status, strings.TrimSpace(string(body)))
}

func readBounded(r io.Reader, maxBytes int64) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, maxBytes+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > maxBytes {
		return nil, fmt.Errorf("stripe response exceeds %d byte limit", maxBytes)
	}
	return b, nil
}

func isBasilOrNewer(apiVersion string) bool {
	v := strings.TrimSpace(apiVersion)
	if v == "" {
		return true
	}
	datePart := strings.SplitN(v, ".", 2)[0]
	return datePart >= "2025-03-31"
}

// FetchInvoice retrieves a Stripe invoice expanded with customer details, payment/tax expansions, and all paginated line items.
func (c *Client) FetchInvoice(ctx context.Context, invoiceID string) ([]byte, error) {
	if c.APIKey == "" {
		return nil, fmt.Errorf("STRIPE_API_KEY is required to fetch %s", invoiceID)
	}
	if err := validateBaseURL(c.base()); err != nil {
		return nil, err
	}
	id := strings.TrimSpace(invoiceID)
	expands := []string{
		"expand[]=customer",
		"expand[]=customer.tax_ids",
	}
	if isBasilOrNewer(c.APIVersion) {
		expands = append(expands,
			"expand[]=payments.data.payment.payment_intent",
			"expand[]=payments.data.payment.charge",
			"expand[]=total_taxes.tax_rate_details.tax_rate",
		)
	} else {
		expands = append(expands,
			"expand[]=charge",
			"expand[]=payment_intent.latest_charge",
			"expand[]=total_tax_amounts.tax_rate",
		)
	}
	endpoint := fmt.Sprintf("%s/invoices/%s?%s", c.base(), url.PathEscape(id), strings.Join(expands, "&"))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	c.setHeaders(req)

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("stripe fetch invoice: %w", err)
	}
	defer resp.Body.Close()

	body, err := readBounded(resp.Body, 4<<20)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, parseStripeErr(resp.StatusCode, body)
	}
	body = c.hydrateBasilLatestCharge(ctx, body)
	return c.expandInvoiceLines(ctx, id, body)
}

func (c *Client) hydrateBasilLatestCharge(ctx context.Context, invRaw []byte) []byte {
	var top map[string]any
	if json.Unmarshal(invRaw, &top) != nil {
		return invRaw
	}
	paymentsObj, ok := top["payments"].(map[string]any)
	if !ok {
		return invRaw
	}
	data, ok := paymentsObj["data"].([]any)
	if !ok {
		return invRaw
	}
	changed := false
	for _, entry := range data {
		pm, ok := entry.(map[string]any)
		if !ok {
			continue
		}
		payObj, ok := pm["payment"].(map[string]any)
		if !ok {
			continue
		}
		pi, ok := payObj["payment_intent"].(map[string]any)
		if !ok {
			continue
		}
		chID, ok := pi["latest_charge"].(string)
		if !ok || !strings.HasPrefix(chID, "ch_") {
			continue
		}
		chURL := fmt.Sprintf("%s/charges/%s", c.base(), url.PathEscape(chID))
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, chURL, nil)
		if err != nil {
			continue
		}
		c.setHeaders(req)
		resp, err := c.httpClient().Do(req)
		if err != nil {
			continue
		}
		chBody, readErr := readBounded(resp.Body, 1<<20)
		resp.Body.Close()
		if readErr != nil || resp.StatusCode < 200 || resp.StatusCode >= 300 {
			continue
		}
		var chObj map[string]any
		if json.Unmarshal(chBody, &chObj) != nil {
			continue
		}
		pi["latest_charge"] = chObj
		changed = true
	}
	if !changed {
		return invRaw
	}
	out, err := json.Marshal(top)
	if err != nil {
		return invRaw
	}
	return out
}

func (c *Client) expandInvoiceLines(ctx context.Context, invoiceID string, invRaw []byte) ([]byte, error) {
	var top map[string]json.RawMessage
	if err := json.Unmarshal(invRaw, &top); err != nil {
		return nil, fmt.Errorf("parse stripe invoice: %w", err)
	}
	linesRaw, ok := top["lines"]
	if !ok {
		return invRaw, nil
	}
	var lw struct {
		HasMore bool              `json:"has_more"`
		Data    []json.RawMessage `json:"data"`
	}
	if err := json.Unmarshal(linesRaw, &lw); err != nil {
		return nil, fmt.Errorf("parse stripe invoice lines: %w", err)
	}
	if !lw.HasMore {
		return invRaw, nil
	}
	var linesObj map[string]json.RawMessage
	if err := json.Unmarshal(linesRaw, &linesObj); err != nil {
		return nil, err
	}

	seen := make(map[string]bool, len(lw.Data))
	combined := make([]json.RawMessage, 0, len(lw.Data))
	var startingAfter string
	extractID := func(item json.RawMessage) string {
		var meta struct {
			ID string `json:"id"`
		}
		if json.Unmarshal(item, &meta) == nil {
			return strings.TrimSpace(meta.ID)
		}
		return ""
	}
	for _, item := range lw.Data {
		combined = append(combined, item)
		if lid := extractID(item); lid != "" {
			seen[lid] = true
			startingAfter = lid
		}
	}

	hasMore := lw.HasMore
	for page := 0; hasMore && page < 50; page++ {
		pageURL := fmt.Sprintf("%s/invoices/%s/lines?limit=100", c.base(), url.PathEscape(invoiceID))
		if startingAfter != "" {
			pageURL += "&starting_after=" + url.QueryEscape(startingAfter)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, pageURL, nil)
		if err != nil {
			return nil, err
		}
		c.setHeaders(req)
		resp, err := c.httpClient().Do(req)
		if err != nil {
			return nil, fmt.Errorf("stripe paginate invoice lines: %w", err)
		}
		pageBody, readErr := readBounded(resp.Body, 4<<20)
		resp.Body.Close()
		if readErr != nil {
			return nil, readErr
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return nil, parseStripeErr(resp.StatusCode, pageBody)
		}
		var pageData struct {
			HasMore bool              `json:"has_more"`
			Data    []json.RawMessage `json:"data"`
		}
		if err := json.Unmarshal(pageBody, &pageData); err != nil {
			return nil, fmt.Errorf("parse stripe invoice lines page: %w", err)
		}
		if len(pageData.Data) == 0 {
			hasMore = false
			break
		}
		lastID := startingAfter
		for _, item := range pageData.Data {
			lid := extractID(item)
			if lid != "" {
				if seen[lid] {
					continue
				}
				seen[lid] = true
				lastID = lid
			}
			combined = append(combined, item)
		}
		hasMore = pageData.HasMore
		if lastID == "" || (hasMore && lastID == startingAfter) {
			break
		}
		startingAfter = lastID
	}
	if hasMore {
		return nil, fmt.Errorf("stripe invoice %s exceeded 50 line pagination pages", invoiceID)
	}

	dataBytes, err := json.Marshal(combined)
	if err != nil {
		return nil, err
	}
	linesObj["data"] = dataBytes
	linesObj["has_more"] = json.RawMessage("false")
	newLinesRaw, err := json.Marshal(linesObj)
	if err != nil {
		return nil, err
	}
	top["lines"] = newLinesRaw
	return json.Marshal(top)
}

type stripeCustomField struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

func (c *Client) fetchCustomerCustomFields(ctx context.Context, customerID string) ([]stripeCustomField, error) {
	endpoint := fmt.Sprintf("%s/customers/%s", c.base(), url.PathEscape(customerID))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	c.setHeaders(req)
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("stripe get customer: %w", err)
	}
	defer resp.Body.Close()
	body, err := readBounded(resp.Body, 1<<20)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, parseStripeErr(resp.StatusCode, body)
	}
	var cust struct {
		Deleted         bool `json:"deleted"`
		InvoiceSettings struct {
			CustomFields []stripeCustomField `json:"custom_fields"`
		} `json:"invoice_settings"`
	}
	if err := json.Unmarshal(body, &cust); err != nil {
		return nil, fmt.Errorf("parse stripe customer %s: %w", customerID, err)
	}
	if cust.Deleted {
		return nil, fmt.Errorf("stripe customer %s has been deleted", customerID)
	}
	return cust.InvoiceSettings.CustomFields, nil
}

func stripeTaxIDTypeForVAT(cleanVAT string) (string, error) {
	if len(cleanVAT) < 2 {
		return "", fmt.Errorf("invalid VAT ID %q", cleanVAT)
	}
	prefix := strings.ToUpper(cleanVAT[:2])
	switch prefix {
	case "AT", "BE", "BG", "CY", "CZ", "DE", "DK", "EE", "EL", "GR",
		"ES", "FI", "FR", "HR", "HU", "IE", "IT", "LT", "LU", "LV",
		"MT", "NL", "PL", "PT", "RO", "SE", "SI", "SK", "XI":
		return "eu_vat", nil
	case "GB":
		return "gb_vat", nil
	case "CH":
		return "ch_vat", nil
	case "NO":
		return "no_vat", nil
	default:
		return "", fmt.Errorf("unsupported Stripe VAT prefix %q for automatic tax_ids tagging (supported: EU/XI/EL, GB, CH, NO)", prefix)
	}
}

func (c *Client) ensureCustomerTaxID(ctx context.Context, customerID, taxType, cleanVAT string) error {
	baseEndpoint := fmt.Sprintf("%s/customers/%s/tax_ids", c.base(), url.PathEscape(customerID))
	var startingAfter string
	for page := 0; page < 50; page++ {
		listEndpoint := baseEndpoint + "?limit=100"
		if startingAfter != "" {
			listEndpoint += "&starting_after=" + url.QueryEscape(startingAfter)
		}
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, listEndpoint, nil)
		if err != nil {
			return err
		}
		c.setHeaders(req)
		resp, err := c.httpClient().Do(req)
		if err != nil {
			return fmt.Errorf("stripe list customer tax_ids: %w", err)
		}
		body, readErr := readBounded(resp.Body, 1<<20)
		resp.Body.Close()
		if readErr != nil {
			return readErr
		}
		if resp.StatusCode < 200 || resp.StatusCode >= 300 {
			return parseStripeErr(resp.StatusCode, body)
		}
		var existing struct {
			HasMore bool `json:"has_more"`
			Data    []struct {
				ID    string `json:"id"`
				Type  string `json:"type"`
				Value string `json:"value"`
			} `json:"data"`
		}
		if err := json.Unmarshal(body, &existing); err != nil {
			return fmt.Errorf("parse stripe customer tax_ids: %w", err)
		}
		alreadyExists := false
		var invalidIDs []string
		for _, tid := range existing.Data {
			if strings.EqualFold(tid.Type, taxType) {
				val := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(tid.Value), " ", ""))
				if strings.EqualFold(val, cleanVAT) {
					alreadyExists = true
				} else if strings.EqualFold(taxType, "eu_vat") && lint.ValidateVATID(val) != nil && strings.TrimSpace(tid.ID) != "" {
					invalidIDs = append(invalidIDs, strings.TrimSpace(tid.ID))
				}
			}
		}
		if alreadyExists {
			for _, badID := range invalidIDs {
				c.deleteCustomerTaxID(ctx, customerID, badID)
			}
			return nil
		}
		for _, badID := range invalidIDs {
			c.deleteCustomerTaxID(ctx, customerID, badID)
		}
		if !existing.HasMore || len(existing.Data) == 0 {
			break
		}
		lastID := strings.TrimSpace(existing.Data[len(existing.Data)-1].ID)
		if lastID == "" || lastID == startingAfter {
			break
		}
		startingAfter = lastID
	}

	form := url.Values{
		"type":  {taxType},
		"value": {cleanVAT},
	}
	postReq, err := http.NewRequestWithContext(ctx, http.MethodPost, baseEndpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	c.setHeaders(postReq)
	postReq.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	postResp, err := c.httpClient().Do(postReq)
	if err != nil {
		return fmt.Errorf("stripe create tax_id: %w", err)
	}
	defer postResp.Body.Close()
	postBody, err := readBounded(postResp.Body, 1<<20)
	if err != nil {
		return err
	}
	if postResp.StatusCode < 200 || postResp.StatusCode >= 300 {
		// Treat tax_id_already_exists gracefully.
		if strings.Contains(string(postBody), "tax_id_already_exists") {
			return nil
		}
		return parseStripeErr(postResp.StatusCode, postBody)
	}
	return nil
}

func (c *Client) deleteCustomerTaxID(ctx context.Context, customerID, taxID string) {
	delURL := fmt.Sprintf("%s/customers/%s/tax_ids/%s", c.base(), url.PathEscape(customerID), url.PathEscape(taxID))
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, delURL, nil)
	if err != nil {
		return
	}
	c.setHeaders(req)
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return
	}
	_, _ = readBounded(resp.Body, 1<<20)
	resp.Body.Close()
}

// TagCustomer propagates BT-10 (invoice_settings.custom_fields + metadata[zh_buyer_ref]) and
// BT-48 (Customer Tax ID type=eu_vat + metadata[zh_vat_id]) onto a Stripe Customer so future
// invoice.finalized webhook events inherit compliant values automatically.
func (c *Client) TagCustomer(ctx context.Context, customerID, buyerRef, vatID string) error {
	if c.APIKey == "" {
		return fmt.Errorf("STRIPE_API_KEY is required to tag customer %s", customerID)
	}
	if err := validateBaseURL(c.base()); err != nil {
		return err
	}
	customerID = strings.TrimSpace(customerID)
	if !strings.HasPrefix(customerID, "cus_") {
		return fmt.Errorf("invalid stripe customer id %q (expected cus_...)", customerID)
	}

	buyerRef = strings.TrimSpace(buyerRef)
	cleanVAT := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(vatID), " ", ""))
	if buyerRef == "" && cleanVAT == "" {
		return fmt.Errorf("at least one of --buyer-ref or --vat-id is required")
	}
	if len(buyerRef) > 140 {
		return fmt.Errorf("buyer-ref exceeds Stripe custom_fields value limit of 140 characters (%d)", len(buyerRef))
	}
	var taxType string
	if cleanVAT != "" {
		if err := lint.ValidateVATID(cleanVAT); err != nil {
			return err
		}
		var err error
		taxType, err = stripeTaxIDTypeForVAT(cleanVAT)
		if err != nil {
			return err
		}
	}

	form := url.Values{}
	if buyerRef != "" {
		fieldName := "PO"
		if lint.IsLeitwegID(buyerRef) {
			fieldName = "Leitweg-ID"
		}
		existingFields, err := c.fetchCustomerCustomFields(ctx, customerID)
		if err != nil {
			return err
		}
		merged := make([]stripeCustomField, 0, len(existingFields)+1)
		replaced := false
		for _, cf := range existingFields {
			l := strings.ToLower(strings.TrimSpace(cf.Name))
			if l == "leitweg-id" || l == "leitweg_id" || l == "po" || l == "bestellnummer" || l == "buyer_reference" || l == strings.ToLower(fieldName) {
				if !replaced {
					merged = append(merged, stripeCustomField{Name: fieldName, Value: buyerRef})
					replaced = true
				}
				continue
			}
			merged = append(merged, cf)
		}
		if !replaced {
			merged = append(merged, stripeCustomField{Name: fieldName, Value: buyerRef})
		}
		if len(merged) > 4 {
			return fmt.Errorf("customer already has %d invoice_settings.custom_fields (Stripe maximum is 4); remove an unused field before adding %q", len(existingFields), fieldName)
		}
		for i, cf := range merged {
			form.Set(fmt.Sprintf("invoice_settings[custom_fields][%d][name]", i), cf.Name)
			form.Set(fmt.Sprintf("invoice_settings[custom_fields][%d][value]", i), cf.Value)
		}
		form.Set("metadata[zh_buyer_ref]", buyerRef)
	}
	if cleanVAT != "" {
		if err := c.ensureCustomerTaxID(ctx, customerID, taxType, cleanVAT); err != nil {
			return err
		}
		form.Set("metadata[zh_vat_id]", cleanVAT)
	}

	endpoint := fmt.Sprintf("%s/customers/%s", c.base(), url.PathEscape(customerID))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	c.setHeaders(req)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return fmt.Errorf("stripe tag customer: %w", err)
	}
	defer resp.Body.Close()

	body, err := readBounded(resp.Body, 1<<20)
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return parseStripeErr(resp.StatusCode, body)
	}
	return nil
}

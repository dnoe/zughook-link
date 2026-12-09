package stripeapi

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const DefaultBaseURL = "https://api.stripe.com/v1"

// Client talks to the Stripe REST API using only the Go standard library.
type Client struct {
	BaseURL    string
	APIKey     string
	HTTPClient *http.Client
}

// NewClient constructs a Stripe API client.
func NewClient(apiKey string) *Client {
	return &Client{
		BaseURL: DefaultBaseURL,
		APIKey:  strings.TrimSpace(apiKey),
		HTTPClient: &http.Client{
			Timeout: 15 * time.Second,
		},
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
	return &http.Client{Timeout: 15 * time.Second}
}

// FetchInvoice retrieves a Stripe invoice expanded with customer metadata.
func (c *Client) FetchInvoice(ctx context.Context, invoiceID string) ([]byte, error) {
	if c.APIKey == "" {
		return nil, fmt.Errorf("STRIPE_API_KEY is required to fetch %s", invoiceID)
	}
	endpoint := fmt.Sprintf("%s/invoices/%s?expand[]=customer", c.base(), url.PathEscape(strings.TrimSpace(invoiceID)))
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.APIKey)

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return nil, fmt.Errorf("stripe fetch invoice: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return nil, err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return nil, fmt.Errorf("stripe api %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return body, nil
}

// TagCustomer updates metadata[zh_buyer_ref] and optional metadata[zh_vat_id] on a Stripe Customer.
func (c *Client) TagCustomer(ctx context.Context, customerID, buyerRef, vatID string) error {
	if c.APIKey == "" {
		return fmt.Errorf("STRIPE_API_KEY is required to tag customer %s", customerID)
	}
	customerID = strings.TrimSpace(customerID)
	if !strings.HasPrefix(customerID, "cus_") {
		return fmt.Errorf("invalid stripe customer id %q (expected cus_...)", customerID)
	}

	form := url.Values{}
	if strings.TrimSpace(buyerRef) != "" {
		form.Set("metadata[zh_buyer_ref]", strings.TrimSpace(buyerRef))
	}
	if strings.TrimSpace(vatID) != "" {
		form.Set("metadata[zh_vat_id]", strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(vatID), " ", "")))
	}
	if len(form) == 0 {
		return fmt.Errorf("at least one of --buyer-ref or --vat-id is required")
	}

	endpoint := fmt.Sprintf("%s/customers/%s", c.base(), url.PathEscape(customerID))
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+c.APIKey)
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")

	resp, err := c.httpClient().Do(req)
	if err != nil {
		return fmt.Errorf("stripe tag customer: %w", err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var errObj struct {
			Error struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(body, &errObj) == nil && errObj.Error.Message != "" {
			return fmt.Errorf("stripe api %d: %s", resp.StatusCode, errObj.Error.Message)
		}
		return fmt.Errorf("stripe api %d: %s", resp.StatusCode, strings.TrimSpace(string(body)))
	}
	return nil
}

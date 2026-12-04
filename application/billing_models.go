package application

// InvoiceResponse is the invoice data returned to the auth service.
type InvoiceResponse struct {
	ID          string `json:"id" db:"id"`
	Number      string `json:"number" db:"number"`
	Date        string `json:"date" db:"date"`
	AmountMinor int64  `json:"amountMinor" db:"amount_minor"`
	Amount      string `json:"amount" db:"-"`
	Currency    string `json:"currency" db:"currency"`
	Status      string `json:"status" db:"status"`
	PDFURL      string `json:"pdfUrl" db:"pdf_url"`
	HostedURL   string `json:"hostedUrl" db:"hosted_url"`
}

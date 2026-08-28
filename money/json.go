package money

import (
	"encoding/json"
	"strconv"

	"github.com/ViseonDev/GoPaymentFramework/errs"
)

type amountJSON struct {
	Value    int64  `json:"value"`
	Currency string `json:"currency"`
}

// MarshalJSON encodes as {"value":1050,"currency":"EUR"}.
func (a Amount) MarshalJSON() ([]byte, error) {
	b := make([]byte, 0, 40)
	b = append(b, `{"value":`...)
	b = strconv.AppendInt(b, a.minor, 10)
	b = append(b, `,"currency":"`...)
	b = append(b, a.currency.code...)
	b = append(b, `"}`...)
	return b, nil
}

// UnmarshalJSON decodes {"value":1050,"currency":"EUR"}.
func (a *Amount) UnmarshalJSON(b []byte) error {
	var v amountJSON
	if err := json.Unmarshal(b, &v); err != nil {
		return errs.Wrap(ErrInvalidFormat.Code, "invalid amount JSON", err)
	}
	c, err := ParseCurrency(v.Currency)
	if err != nil {
		return err
	}
	*a = Amount{v.Value, c}
	return nil
}

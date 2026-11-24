package notejson

import (
	"encoding/json"
	"fmt"

	privacyamount "github.com/DELIGHT-LABS/clairveil/x/privacy/amount"
	privacycrypto "github.com/DELIGHT-LABS/clairveil/x/privacy/crypto"
	privacytypes "github.com/DELIGHT-LABS/clairveil/x/privacy/types"
)

// Note is the explicit list-notes and prepared-transfer JSON representation.
type Note struct {
	SpendX     json.Number `json:"rsx"`
	SpendY     json.Number `json:"rsy"`
	ViewX      json.Number `json:"rvx"`
	ViewY      json.Number `json:"rvy"`
	Amount     string      `json:"am"`
	Asset      json.Number `json:"as"`
	Randomness json.Number `json:"rn"`
	Memo       string      `json:"mm"`
}

func DecimalField(v privacycrypto.FieldValue) json.Number {
	raw := v.Bytes()
	var digits [78]byte
	for _, b := range raw {
		carry := uint16(b)
		for i := len(digits) - 1; i >= 0; i-- {
			n := uint16(digits[i])*256 + carry
			digits[i], carry = byte(n%10), n/10
		}
	}
	start := 0
	for start < len(digits)-1 && digits[start] == 0 {
		start++
	}
	for i := range digits {
		digits[i] += '0'
	}
	return json.Number(string(digits[start:]))
}

func ParseDecimalField(text json.Number) (privacycrypto.FieldValue, error) {
	if len(text) == 0 || len(text) > 78 {
		return privacycrypto.FieldValue{}, fmt.Errorf("invalid field decimal length")
	}
	var raw [32]byte
	for _, d := range text {
		if d < '0' || d > '9' {
			return privacycrypto.FieldValue{}, fmt.Errorf("invalid field decimal")
		}
		carry := uint16(d - '0')
		for i := 31; i >= 0; i-- {
			n := uint16(raw[i])*10 + carry
			raw[i], carry = byte(n), n>>8
		}
		if carry != 0 {
			return privacycrypto.FieldValue{}, fmt.Errorf("field exceeds 256 bits")
		}
	}
	return privacycrypto.ParseFieldValueBE32(raw[:])
}

func FromSecret(n privacytypes.SecretNoteV1) Note {
	return Note{
		SpendX: DecimalField(n.ReceiverSpendPubKeyX), SpendY: DecimalField(n.ReceiverSpendPubKeyY),
		ViewX: DecimalField(n.ReceiverViewPubKeyX), ViewY: DecimalField(n.ReceiverViewPubKeyY),
		Amount: n.Amount.String(), Asset: DecimalField(n.AssetID), Randomness: DecimalField(n.Randomness), Memo: n.Memo,
	}
}

func (w Note) SecretNote() (privacytypes.SecretNoteV1, error) {
	var fields [6]privacycrypto.FieldValue
	for i, v := range []json.Number{w.SpendX, w.SpendY, w.ViewX, w.ViewY, w.Asset, w.Randomness} {
		f, e := ParseDecimalField(v)
		if e != nil {
			return privacytypes.SecretNoteV1{}, e
		}
		fields[i] = f
	}
	value, e := privacyamount.Parse(w.Amount)
	if e != nil {
		return privacytypes.SecretNoteV1{}, e
	}
	n, e := privacytypes.NewSecretNoteV1(fields[0], fields[1], fields[2], fields[3], value, fields[4], fields[5], w.Memo)
	if e != nil {
		return privacytypes.SecretNoteV1{}, e
	}
	return *n, nil
}

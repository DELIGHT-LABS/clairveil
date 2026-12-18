package wallet

import (
	"bytes"
	"time"

	"github.com/DELIGHT-LABS/clairveil/x/privacy/crypto/auditfield"
	"google.golang.org/protobuf/encoding/protowire"
)

// Message contains the verified V2 Any payload. Its bytes still require
// normal transaction construction and signing by the host wallet.
type Message struct {
	typeURL  string
	value    []byte
	snapshot Snapshot
	expires  int64
}

func (m *Message) TypeURL() string { return m.typeURL }
func (m *Message) Value() []byte   { return bytes.Clone(m.value) }

// ValidFor checks the namespace and expiry immediately before submission.
// The wallet also checks chain readiness, accepted roots and spent notes.
func (m *Message) ValidFor(current Snapshot, now time.Time) bool {
	return m != nil && !now.IsZero() && now.Unix() < m.expires && current.Validate() == nil && m.snapshot.SameNamespace(current)
}

// Only the public, immutable wire parts survive preparation, along with the
// one-use witness. Keep the field order in proto/clairveil/privacy/v2/tx.proto.
// Native conformance tests re-encode these with the chain's generated types.
type messageParts struct {
	typeURL       string
	proofField    protowire.Number
	before, after []byte
}

func field(dst []byte, n protowire.Number, b []byte) []byte {
	return protowire.AppendBytes(protowire.AppendTag(dst, n, protowire.BytesType), b)
}
func integer(dst []byte, n protowire.Number, v uint64) []byte {
	return protowire.AppendVarint(protowire.AppendTag(dst, n, protowire.VarintType), v)
}
func (p *preparation) effect(i int) []byte {
	a := p.aux[i]
	out := field(nil, 1, p.commitments[i][:])
	out = field(out, 2, a.RecoveryCiphertext)
	if len(a.ViewTag) > 0 {
		out = field(out, 3, a.ViewTag)
	}
	if !a.SelfFullDigest.IsZero() {
		out = field(out, 9, a.SelfFullDigest[:])
	}
	return out
}

func (p *preparation) messageParts(envelope []byte) messageParts {
	var m messageParts
	b := field(nil, 1, []byte(p.tx.Creator))
	switch p.kind {
	case auditfield.KindDeposit:
		m.typeURL, m.proofField = "/clairveil.privacy.v2.MsgDeposit", 4
		b = field(b, 2, []byte(p.tx.Amount.String()+p.tx.Denom))
		b = field(b, 3, p.effect(0))
	case auditfield.KindWithdraw:
		m.typeURL, m.proofField = "/clairveil.privacy.v2.MsgWithdraw", 6
		b = field(b, 2, []byte(p.tx.Amount.String()+p.tx.Denom))
		b = field(b, 3, []byte(p.recipient))
		b = field(b, 4, p.root[:])
		b = field(b, 5, p.nullifiers[0][:])
	case auditfield.KindTransfer2x2:
		m.typeURL, m.proofField = "/clairveil.privacy.v2.MsgTransfer", 5
		b = field(b, 2, p.root[:])
		for _, nf := range p.nullifiers {
			b = field(b, 3, nf[:])
		}
		for i := range p.aux {
			b = field(b, 4, p.effect(i))
		}
	}
	auth := field(nil, 1, p.tx.Snapshot.Key.IDBytes())
	auth = integer(auth, 2, p.tx.Snapshot.Epoch)
	auth = field(auth, 3, envelope)
	m.before = b
	m.after = integer(nil, m.proofField+1, uint64(p.tx.ExpiresAtUnix))
	m.after = field(m.after, m.proofField+2, auth)
	return m
}

func (s *preparedState) message(proof []byte) *Message {
	m := s.wire
	value := field(bytes.Clone(m.before), m.proofField, proof)
	return &Message{typeURL: m.typeURL, value: append(value, m.after...), snapshot: s.snapshot, expires: s.expires}
}

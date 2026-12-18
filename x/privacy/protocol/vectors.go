package protocol

import (
	"fmt"
	"math/big"

	privacycrypto "github.com/DELIGHT-LABS/clairveil/x/privacy/crypto"
)

type BatchVectorKindV1 string

const (
	BatchVectorNullifierV1      BatchVectorKindV1 = "nullifier"
	BatchVectorCommitmentV1     BatchVectorKindV1 = "commitment"
	BatchVectorUserDisclosureV1 BatchVectorKindV1 = "user_disclosure"
	BatchVectorFullDisclosureV1 BatchVectorKindV1 = "full_disclosure"
)

func (k BatchVectorKindV1) Capacity() (uint32, error) {
	switch k {
	case BatchVectorNullifierV1:
		return BatchJoinSplitV1MaxInputs, nil
	case BatchVectorCommitmentV1, BatchVectorUserDisclosureV1, BatchVectorFullDisclosureV1:
		return BatchJoinSplitV1MaxOutputs, nil
	default:
		return 0, fmt.Errorf("unsupported batch vector kind %q", k)
	}
}

func (k BatchVectorKindV1) domainLabel(part string) (string, error) {
	if _, err := k.Capacity(); err != nil {
		return "", err
	}
	switch part {
	case "leaf", "node", "root":
		return fmt.Sprintf("clairveil.batch-vector.%s.%s.v1", k, part), nil
	default:
		return "", fmt.Errorf("unsupported batch vector domain part %q", part)
	}
}

// ComputeBatchVectorRootV1 commits to an exact-capacity vector. Active slots
// are the prefix [0,count); every disabled value must be the canonical zero
// sentinel. Capacity is one or two for audit-field single/2x2 vectors, or the
// existing kind-specific 16/32 batch capacity. This makes count, order, vector
// type, and enabled state explicit.
func ComputeBatchVectorRootV1(kind BatchVectorKindV1, count uint32, values []*big.Int) (*big.Int, error) {
	capacity, err := kind.Capacity()
	if err != nil {
		return nil, err
	}
	// Audit-field vectors also have exact capacities one and two. The existing
	// kind-specific 16/32 capacities remain the only larger accepted shapes.
	if len(values) == 1 || len(values) == 2 {
		capacity = uint32(len(values))
	}
	if count > capacity {
		return nil, fmt.Errorf("%s vector count %d exceeds capacity %d", kind, count, capacity)
	}
	if count == 0 {
		return nil, fmt.Errorf("%s vector count must be in [1,%d]", kind, capacity)
	}
	if len(values) != int(capacity) {
		return nil, fmt.Errorf("%s vector must contain exactly %d values, got %d", kind, capacity, len(values))
	}

	leafLabel, _ := kind.domainLabel("leaf")
	nodeLabel, _ := kind.domainLabel("node")
	rootLabel, _ := kind.domainLabel("root")
	leafDomain := DomainFieldV1(leafLabel)
	nodeDomain := DomainFieldV1(nodeLabel)
	rootDomain := DomainFieldV1(rootLabel)

	layer := make([]*big.Int, capacity)
	for i := uint32(0); i < capacity; i++ {
		value := values[i]
		if err := ValidateIntentFieldElement(fmt.Sprintf("%s vector value %d", kind, i), value); err != nil {
			return nil, err
		}
		enabled := i < count
		if !enabled && value.Sign() != 0 {
			return nil, fmt.Errorf("%s vector disabled value %d must be zero", kind, i)
		}
		if enabled && value.Sign() == 0 {
			return nil, fmt.Errorf("%s vector active value %d must be non-zero", kind, i)
		}
		enabledField := big.NewInt(0)
		if enabled {
			enabledField = big.NewInt(1)
		}
		layer[i] = privacycrypto.MimcHash(leafDomain, new(big.Int).SetUint64(uint64(i)), enabledField, value)
	}

	for level := uint32(0); len(layer) > 1; level++ {
		next := make([]*big.Int, len(layer)/2)
		for i := 0; i < len(layer); i += 2 {
			next[i/2] = privacycrypto.MimcHash(nodeDomain, new(big.Int).SetUint64(uint64(level)), layer[i], layer[i+1])
		}
		layer = next
	}

	return privacycrypto.MimcHash(
		rootDomain,
		new(big.Int).SetUint64(uint64(capacity)),
		new(big.Int).SetUint64(uint64(count)),
		layer[0],
	), nil
}

// ComputeBatchUserDisclosureVectorRootV1 applies the explicit per-output
// user-leaf contract before the generic fixed-capacity vector tree:
//
//	user_value_i = MiMC(USER_DISCLOSURE_LEAF_V1_DOMAIN,
//	  i, enabled_i, policy_i, raw_user_digest_i)
//
// Disabled slots require policy=0 and raw digest=0 and use the canonical zero
// value for the outer vector leaf. Active all-private outputs use policy=0 and
// raw digest=0 but still produce a non-zero, enabled user value.
func ComputeBatchUserDisclosureVectorRootV1(count uint32, policies []uint32, rawDigests []*big.Int) (*big.Int, error) {
	capacity := BatchJoinSplitV1MaxOutputs
	if count == 0 || count > capacity {
		return nil, fmt.Errorf("user disclosure vector count must be in [1,%d]", capacity)
	}
	if len(policies) != int(capacity) || len(rawDigests) != int(capacity) {
		return nil, fmt.Errorf("user disclosure vector requires exactly %d policies and raw digests", capacity)
	}
	values := make([]*big.Int, capacity)
	domain := DomainFieldV1(BatchUserDisclosureLeafV1DomainLabel)
	for i := uint32(0); i < capacity; i++ {
		raw := rawDigests[i]
		if err := ValidateIntentFieldElement(fmt.Sprintf("user disclosure raw digest %d", i), raw); err != nil {
			return nil, err
		}
		policy := policies[i]
		if policy > TransferPrivacyPolicyDiscloseAmountToFrom {
			return nil, fmt.Errorf("user disclosure policy %d at output %d exceeds 3-bit policy", policy, i)
		}
		if i >= count {
			if policy != TransferPrivacyPolicyAllPrivate || raw.Sign() != 0 {
				return nil, fmt.Errorf("disabled user disclosure output %d must use zero policy and raw digest", i)
			}
			values[i] = new(big.Int)
			continue
		}
		if policy == TransferPrivacyPolicyAllPrivate && raw.Sign() != 0 {
			return nil, fmt.Errorf("all-private output %d must use zero raw user disclosure digest", i)
		}
		if policy != TransferPrivacyPolicyAllPrivate && raw.Sign() == 0 {
			return nil, fmt.Errorf("disclosed output %d must use a non-zero raw user disclosure digest", i)
		}
		values[i] = privacycrypto.MimcHash(
			domain,
			new(big.Int).SetUint64(uint64(i)),
			big.NewInt(1),
			new(big.Int).SetUint64(uint64(policy)),
			raw,
		)
		if values[i].Sign() == 0 {
			return nil, fmt.Errorf("active user disclosure value %d must be non-zero", i)
		}
	}
	return ComputeBatchVectorRootV1(BatchVectorUserDisclosureV1, count, values)
}

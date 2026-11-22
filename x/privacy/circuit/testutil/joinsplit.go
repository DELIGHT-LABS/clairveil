// Package testutil holds expectations shared by circuit and artifact tests.
package testutil

// NoteV1JoinSplitConstraints pins the inner BN254 R1CS compiled by
// TestJoinSplitCircuitEnforcesDisclosureBlindingSeparationV1 with gnark v0.16.3.
// The archived post-rotation R1CS from 25c17ef used v0.14.0 and had 99,775.
const NoteV1JoinSplitConstraints = 96_024

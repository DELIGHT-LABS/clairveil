# Provenance of the generated Fiat-Crypto code

[Korean version](PROVENANCE-kr.md)

- Fiat-Crypto v0.1.6 generated the code with `word-by-word-montgomery`, Go, word64.
- The generator SHA-256 is `a7fc34984f6a82c05227abb2efe622f8c49d6ea95c1d94b7d1daf23034efa6d7`.
- The modulus is `21888242871839275222246405745257275088548364400416034343698204186575808495617`.
- The generated file is `fiat_p64.go` with SHA-256 `e5ab56d5bc1b0fa0ef6f94885c5a279680620085770c3821b9c9d1696711fb1c`.
- The generated package is `bn254fr`.
- The header of the generated file preserves the exact generator arguments verbatim.
- The upstream source commit reviewed was `4e6d875bbb5e81fc240a31239f154da3b0b7582e`.
- Equivalence between the release binary and a hermetic build of the source above has not been established. Vendoring relies on the pinned hash of the generated file and differential checks in the product.
- The Fiat-Crypto name does not imply formal verification of the Go backend or the compiled output, or certification of constant-time behavior.
- License notices appear in `COPYRIGHT`, `LICENSE-MIT`, `LICENSE-APACHE`.

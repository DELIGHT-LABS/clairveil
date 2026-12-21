# Provenance of the generated Fiat-Crypto code

[Korean version](PROVENANCE-kr.md)

- Fiat-Crypto v0.1.6 generated the code with `word-by-word-montgomery`, Go, word64.
- The generator SHA-256 is `a7fc34984f6a82c05227abb2efe622f8c49d6ea95c1d94b7d1daf23034efa6d7`.
- `GENERATOR.json` records the exact generator arguments. The historical temporary path in that file is part of the original provenance. The runtime does not depend on it.
- The modulus is `2736030358979909402780800718157159386076813972158567259200215660948447373041`.
- The generated file is `fiat_q64.go` with SHA-256 `cacf057e59044206a35180851d7de7da60cd02c68df984b9e89e6fd9369b534e`.
- The generated package is `scalarct`.
- The upstream source commit reviewed was `4e6d875bbb5e81fc240a31239f154da3b0b7582e`.
- Equivalence between the release binary and a hermetic build of the source above has not been established. Vendoring relies on the pinned hash of the generated file and differential checks in the product.
- The Fiat-Crypto name does not imply formal verification of the Go backend or the compiled output, or certification of constant-time behavior.
- License notices appear in `COPYRIGHT`, `LICENSE-MIT`, `LICENSE-APACHE`.

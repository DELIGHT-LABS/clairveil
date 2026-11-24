package cli

import (
	"encoding/json"

	"github.com/DELIGHT-LABS/clairveil/internal/notejson"
	privacytypes "github.com/DELIGHT-LABS/clairveil/x/privacy/types"
)

// displayedNote is the explicit list-notes JSON export boundary. SecretNoteV1
// itself remains nonserializable; this preserves the existing numeric JSON
// fields without building a private math/big note for display.
type displayedNote struct{ privacytypes.SecretNoteV1 }

func (n displayedNote) MarshalJSON() ([]byte, error) {
	return json.Marshal(notejson.FromSecret(n.SecretNoteV1))
}

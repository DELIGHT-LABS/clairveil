package scan

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	cmttypes "github.com/cometbft/cometbft/rpc/core/types"
	"github.com/cosmos/gogoproto/proto"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	privacyidentity "github.com/DELIGHT-LABS/clairveil/x/privacy/client/sdk/identity"
	privacycrypto "github.com/DELIGHT-LABS/clairveil/x/privacy/crypto"
	privacytypes "github.com/DELIGHT-LABS/clairveil/x/privacy/types"
)

type PrivacyTxSource interface {
	LatestBlockHeight(ctx context.Context) (int64, error)
	SearchPrivacyTxs(ctx context.Context, afterHeight int64, page, limit int) ([]*cmttypes.ResultTx, error)
}

type PrivacyScanEventSource interface {
	ScanPrivacyEvents(ctx context.Context, afterHeight int64, afterSequence uint64, limit int) (*privacytypes.QueryScanEventsResponse, error)
}

// PrivacyScanV2Source includes the matching event summary on each page carrying an output.
type PrivacyScanV2Source interface {
	PrivacyScan(ctx context.Context, after *privacytypes.PrivacyScanCursorV1, outputLimit, eventLimit uint32, maxEncodedBytes uint64, eventTypes []string) (*privacytypes.QueryPrivacyScanResponse, error)
}

type NullifierUsageChecker interface {
	CheckNullifierUsed(ctx context.Context, nullifierHex string) (bool, error)
}

type BatchNullifierUsageChecker interface {
	CheckNullifiersUsed(ctx context.Context, nullifierHexes []string) (map[string]bool, error)
}

type SyncObserver interface {
	OnForcedRescan()
	OnRollbackReset(cachedHeight, currentHeight int64)
	OnSyncRange(fromHeight, toHeight int64)
	OnNotesFound(txHash string, count int)
}

type walletNetworkSource interface {
	WalletNetwork(ctx context.Context, expectedChainID string) (*WalletNetwork, error)
}

type SyncInput struct {
	// Network supplies an already verified identity for both source and checker.
	// A one-shot scan can start empty when neither it nor the source identifies the network.
	Network                    *WalletNetwork
	UserAddress                string
	RootSeed                   []byte
	Wallet                     *LocalWalletData
	ForceRescan                bool
	PageLimit                  int
	SkipViewTagMismatch        bool
	PrivacyScanEventLimit      uint32
	PrivacyScanMaxEncodedBytes uint64
}

type SyncDiagnostics struct {
	LoadedLastHeight  int64 `json:"loaded_last_height"`
	LoadedNoteCount   int   `json:"loaded_note_count"`
	ScannedFromHeight int64 `json:"scanned_from_height"`
	ScannedToHeight   int64 `json:"scanned_to_height"`
	ForcedRescan      bool  `json:"forced_rescan"`
	RollbackReset     bool  `json:"rollback_reset"`
	NormalizedCache   bool  `json:"normalized_cache"`
	NewNotesFound     int   `json:"new_notes_found"`
	FinalNoteCount    int   `json:"final_note_count"`
}

type SyncResult struct {
	Wallet        *LocalWalletData
	Notes         []SecretFoundNote
	Diagnostics   SyncDiagnostics
	WalletChanged bool
}

var errUnsupportedScanEventsVersion = errors.New("unsupported scan events version")

func SyncNotes(
	ctx context.Context,
	source PrivacyTxSource,
	checker NullifierUsageChecker,
	observer SyncObserver,
	input SyncInput,
) (*SyncResult, error) {
	if source == nil {
		return nil, fmt.Errorf("a privacy tx source is required to scan notes")
	}
	if checker == nil {
		return nil, fmt.Errorf("a nullifier checker is required to scan notes")
	}
	if input.UserAddress == "" {
		return nil, fmt.Errorf("a transparent --from account is required to scan shielded notes")
	}
	if len(input.RootSeed) == 0 {
		return nil, fmt.Errorf("a privacy root seed is required to scan shielded notes")
	}
	if ctx == nil {
		ctx = context.Background()
	}

	if err := ctx.Err(); err != nil {
		return nil, err
	}

	pageLimit := input.PageLimit
	if pageLimit <= 0 {
		pageLimit = 100
	}

	wallet := &LocalWalletData{Notes: []SecretFoundNote{}}
	if input.Wallet != nil {
		*wallet = *input.Wallet
		wallet.Notes = slices.Clone(input.Wallet.Notes)
	}

	diagnostics := SyncDiagnostics{
		LoadedLastHeight: wallet.LastHeight,
		LoadedNoteCount:  len(wallet.Notes),
	}
	walletChanged := false
	spendScalar, spendPub, _, err := privacyidentity.DeriveSpendKeys(input.RootSeed)
	if err != nil {
		return nil, fmt.Errorf("derive spend key: %w", err)
	}
	viewScalar, viewPub, _, err := privacyidentity.DeriveViewKeys(input.RootSeed)
	if err != nil {
		return nil, fmt.Errorf("derive view key: %w", err)
	}
	scanOptions := processOptions{
		SkipViewTagMismatch: input.SkipViewTagMismatch && !input.ForceRescan,
		EventLimit:          input.PrivacyScanEventLimit,
		MaxEncodedBytes:     input.PrivacyScanMaxEncodedBytes,
	}

	network := input.Network
	if network == nil {
		if identified, ok := source.(walletNetworkSource); ok {
			var err error
			network, err = identified.WalletNetwork(ctx, "")
			if err != nil {
				return nil, err
			}
			if network == nil {
				return nil, fmt.Errorf("scan source did not verify a wallet network")
			}
		}
	}
	if network == nil && (wallet.Network != (NetworkIdentity{}) || wallet.LastHeight != 0 ||
		wallet.LastSequence != 0 || wallet.LastOutputIndex != 0 || len(wallet.Notes) != 0) {
		return nil, fmt.Errorf("a verified network is required to reuse wallet state")
	}
	networkChanged := false
	if network != nil {
		if err := network.Identity.validate(); err != nil {
			return nil, err
		}
		networkChanged = wallet.Network != network.Identity
		wallet.Network = network.Identity
	}

	currentHeight, err := source.LatestBlockHeight(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to get node status: %w", err)
	}
	rollback := !networkChanged && !input.ForceRescan && wallet.LastHeight > currentHeight
	if input.ForceRescan && observer != nil {
		observer.OnForcedRescan()
	}
	if rollback && observer != nil {
		observer.OnRollbackReset(wallet.LastHeight, currentHeight)
	}
	var retainedNotes []SecretFoundNote
	if networkChanged || input.ForceRescan || rollback {
		spendX, spendY, err := privacycrypto.PublicPointFieldValues(*spendPub)
		if err != nil {
			return nil, err
		}
		viewX, viewY, err := privacycrypto.PublicPointFieldValues(*viewPub)
		if err != nil {
			return nil, err
		}
		retainedNotes, err = network.recoverGenesisNotes(wallet.Notes, spendX, spendY, viewX, viewY)
		if err != nil {
			return nil, err
		}
		if !networkChanged {
			// A lagging node may omit even the output of a confirmed spend.
			// Keep it in the saved wallet until it can be rediscovered.
			for _, note := range wallet.Notes {
				if note.IsSpent {
					retainedNotes = append(retainedNotes, note)
				}
			}
		}
		wallet.Notes = []SecretFoundNote{}
		wallet.LastHeight, wallet.LastSequence, wallet.LastOutputIndex = 0, 0, 0
		scanOptions.SkipViewTagMismatch = false
		walletChanged = true
		diagnostics.ForcedRescan = input.ForceRescan
		diagnostics.RollbackReset = rollback
	}
	if normalizedNotes, changed := NormalizeFoundNotes(wallet.Notes); changed {
		wallet.Notes = normalizedNotes
		walletChanged = true
		diagnostics.NormalizedCache = true
	}

	diagnostics.ScannedToHeight = currentHeight
	_, typed := source.(PrivacyScanV2Source)
	resumeAtTip := typed && currentHeight == wallet.LastHeight && wallet.LastSequence != 0 && wallet.LastSequence != ^uint64(0)
	if currentHeight > wallet.LastHeight || resumeAtTip {
		diagnostics.ScannedFromHeight = wallet.LastHeight + 1
		if resumeAtTip {
			diagnostics.ScannedFromHeight = wallet.LastHeight
		}
		if observer != nil {
			observer.OnSyncRange(diagnostics.ScannedFromHeight, currentHeight)
		}

		newNotes, changed, err := syncNewNotes(ctx, source, observer, input.RootSeed, &spendScalar, &viewScalar, wallet, pageLimit, scanOptions)
		if err != nil {
			return nil, err
		}
		walletChanged = walletChanged || changed
		diagnostics.NewNotesFound += newNotes

		if !typed {
			wallet.LastHeight = currentHeight
			wallet.LastSequence = ^uint64(0)
			wallet.LastOutputIndex = ^uint32(0)
			walletChanged = true
		}
	}

	// Normalization keeps scan metadata and merges confirmed spend status.
	wallet.Notes = append(wallet.Notes, retainedNotes...)
	if normalizedNotes, changed := NormalizeFoundNotes(wallet.Notes); changed {
		wallet.Notes = normalizedNotes
		walletChanged = true
		diagnostics.NormalizedCache = true
	}

	spentChanged, err := markSpentStatuses(ctx, checker, wallet.Notes)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	walletChanged = walletChanged || spentChanged
	finalResults := make([]SecretFoundNote, len(wallet.Notes))
	copy(finalResults, wallet.Notes)
	diagnostics.FinalNoteCount = len(finalResults)
	// A promotion or a chain switch builds an independent wallet.
	if input.Wallet != nil && !networkChanged {
		*input.Wallet = *wallet
		wallet = input.Wallet
	}

	return &SyncResult{
		Wallet:        wallet,
		Notes:         finalResults,
		Diagnostics:   diagnostics,
		WalletChanged: walletChanged,
	}, nil
}

func syncNewNotes(
	ctx context.Context,
	source PrivacyTxSource,
	observer SyncObserver,
	rootSeed []byte,
	spendScalar *privacycrypto.SecretScalar,
	viewScalar *privacycrypto.SecretScalar,
	wallet *LocalWalletData,
	pageLimit int,
	scanOptions processOptions,
) (int, bool, error) {
	if typedSource, ok := source.(PrivacyScanV2Source); ok {
		// Typed query failures are terminal. Falling back to minimal ABCI events
		// would silently omit batch ciphertexts.
		return syncNewNotesFromPrivacyScanV2(ctx, typedSource, observer, rootSeed, spendScalar, viewScalar, wallet, pageLimit, scanOptions)
	}
	if scanSource, ok := source.(PrivacyScanEventSource); ok {
		newNotes, changed, err := syncNewNotesFromScanEvents(ctx, scanSource, observer, rootSeed, spendScalar, viewScalar, wallet, pageLimit, scanOptions)
		if err == nil {
			return newNotes, changed, nil
		}
		if !changed && shouldFallbackFromScanEvents(err) {
			return syncNewNotesFromTxSearch(ctx, source, observer, rootSeed, spendScalar, viewScalar, wallet, pageLimit, scanOptions)
		}
		return newNotes, changed, err
	}
	return syncNewNotesFromTxSearch(ctx, source, observer, rootSeed, spendScalar, viewScalar, wallet, pageLimit, scanOptions)
}

func syncNewNotesFromPrivacyScanV2(ctx context.Context, source PrivacyScanV2Source, observer SyncObserver, rootSeed []byte, spendScalar, viewScalar *privacycrypto.SecretScalar, wallet *LocalWalletData, pageLimit int, scanOptions processOptions) (int, bool, error) {
	startCursor := &privacytypes.PrivacyScanCursorV1{Height: wallet.LastHeight, GlobalSequence: wallet.LastSequence, OutputIndex: wallet.LastOutputIndex}
	cursor := &privacytypes.PrivacyScanCursorV1{Height: startCursor.Height, GlobalSequence: startCursor.GlobalSequence, OutputIndex: startCursor.OutputIndex}
	seen := make(map[string]struct{}, len(wallet.Notes))
	selfViewByEvent := make(map[string]bool)
	newlyFound := make([]SecretFoundNote, 0)
	for _, note := range wallet.Notes {
		seen[foundNoteIdentityKey(note)] = struct{}{}
	}
	var priorOutputCount uint32
	var announced []*privacytypes.PrivacyScanSummaryV2
	for {
		if err := ctx.Err(); err != nil {
			return 0, false, err
		}
		// Request every typed event so zero-output summaries can prove any cursor
		// advance beyond the final returned output without a lossy filtered gap.
		response, err := source.PrivacyScan(ctx, cursor, uint32(pageLimit), scanOptions.EventLimit, scanOptions.MaxEncodedBytes, nil)
		if err != nil {
			return 0, false, fmt.Errorf("failed typed privacy scan (ABCI fallback disabled): %w", err)
		}
		if response == nil || response.NextCursor == nil {
			return 0, false, fmt.Errorf("typed privacy scan response/cursor is unavailable")
		}
		if err := validateTypedScanResponseForSync(response, cursor, selfViewByEvent); err != nil {
			return 0, false, fmt.Errorf("invalid typed privacy scan response: %w", err)
		}
		priorOutputCount, err = privacytypes.ValidatePrivacyScanEventCompletion(cursor, priorOutputCount, response)
		if err != nil {
			return 0, false, err
		}
		announced, err = nextAnnouncedScanSummaries(announced, response)
		if err != nil {
			return 0, false, err
		}
		for _, output := range response.Outputs {
			found, decryptErr := ProcessSecretPrivacyScanOutput(output, rootSeed, spendScalar, viewScalar, scanOptions.SkipViewTagMismatch)
			if decryptErr != nil {
				if errors.Is(decryptErr, ErrPrivacyScanOutputNotOwned) {
					continue
				}
				return 0, false, fmt.Errorf("invalid typed privacy scan output: %w", decryptErr)
			}
			key := foundNoteIdentityKey(*found)
			if _, duplicate := seen[key]; duplicate {
				continue
			}
			seen[key] = struct{}{}
			newlyFound = append(newlyFound, *found)
		}
		if compareScanCursor(response.NextCursor, cursor) < 0 || (response.HasMore && compareScanCursor(response.NextCursor, cursor) <= 0) {
			return 0, false, fmt.Errorf("typed privacy scan cursor did not advance")
		}
		cursor = &privacytypes.PrivacyScanCursorV1{Height: response.NextCursor.Height, GlobalSequence: response.NextCursor.GlobalSequence, OutputIndex: response.NextCursor.OutputIndex}
		if !response.HasMore {
			break
		}
	}
	wallet.Notes = append(wallet.Notes, newlyFound...)
	wallet.LastHeight, wallet.LastSequence, wallet.LastOutputIndex = cursor.Height, cursor.GlobalSequence, cursor.OutputIndex
	if observer != nil {
		for _, found := range newlyFound {
			observer.OnNotesFound(found.TxHash, 1)
		}
	}
	changed := len(newlyFound) > 0 || compareScanCursor(cursor, startCursor) != 0
	return len(newlyFound), changed, nil
}

// Keep the summary until the cursor has consumed its final output.
func nextAnnouncedScanSummaries(prior []*privacytypes.PrivacyScanSummaryV2, page *privacytypes.QueryPrivacyScanResponse) ([]*privacytypes.PrivacyScanSummaryV2, error) {
	var upcoming []*privacytypes.PrivacyScanSummaryV2
	for _, summary := range page.Summaries {
		if len(prior) > 0 && proto.Equal(prior[0], summary) {
			prior = prior[1:]
		}
		if summary.OutputCount == 0 {
			continue
		}
		lastOutput := &privacytypes.PrivacyScanCursorV1{Height: summary.Height, GlobalSequence: summary.GlobalSequence, OutputIndex: summary.OutputCount - 1}
		if compareScanCursor(lastOutput, page.NextCursor) > 0 {
			upcoming = append(upcoming, proto.Clone(summary).(*privacytypes.PrivacyScanSummaryV2))
		}
	}
	if len(prior) != 0 {
		return nil, fmt.Errorf("typed page omitted or changed a previously announced output event")
	}
	return upcoming, nil
}

func validateTypedScanResponseForSync(response *privacytypes.QueryPrivacyScanResponse, after *privacytypes.PrivacyScanCursorV1, selfViewByEvent map[string]bool) error {
	if response.ScanSchemaVersion != privacytypes.PrivacyScanSchemaVersionV2 {
		return fmt.Errorf("unsupported scan schema version %q", response.ScanSchemaVersion)
	}
	summaries := make(map[string]*privacytypes.PrivacyScanSummaryV2, len(response.Summaries))
	for _, summary := range response.Summaries {
		if summary == nil {
			return fmt.Errorf("nil typed summary")
		}
		key := fmt.Sprintf("%d/%d", summary.Height, summary.GlobalSequence)
		if _, duplicate := summaries[key]; duplicate {
			return fmt.Errorf("duplicate typed summary %s", key)
		}
		summaries[key] = summary
	}
	previous := after
	for _, output := range response.Outputs {
		if output == nil {
			return fmt.Errorf("nil typed output")
		}
		summary := summaries[fmt.Sprintf("%d/%d", output.Height, output.GlobalSequence)]
		if err := privacytypes.ValidatePrivacyScanOutputIdentity(summary, output); err != nil {
			return err
		}
		cursor := &privacytypes.PrivacyScanCursorV1{Height: output.Height, GlobalSequence: output.GlobalSequence, OutputIndex: output.OutputIndex}
		if previous != nil && compareScanCursor(cursor, previous) <= 0 {
			return fmt.Errorf("typed outputs are not strictly ordered")
		}
		if previous != nil && previous.Height == cursor.Height && previous.GlobalSequence == cursor.GlobalSequence && cursor.OutputIndex != previous.OutputIndex+1 {
			return fmt.Errorf("typed output indices are not contiguous")
		}
		if previous != nil && (previous.Height != cursor.Height || previous.GlobalSequence != cursor.GlobalSequence) && cursor.OutputIndex != 0 {
			return fmt.Errorf("typed event output does not start at zero")
		}
		// Audit-field batches bind an optional self-view envelope per output.
		if output.EventType == privacytypes.EventTypeBatchTransferV1 && output.CircuitSetId != privacytypes.AuditFieldCircuitSetID {
			event := fmt.Sprintf("%d/%d", output.Height, output.GlobalSequence)
			selfViewPresent := len(output.SelfViewDisclosurePayload) > 0
			if expected, exists := selfViewByEvent[event]; exists && expected != selfViewPresent {
				return fmt.Errorf("batch self-view disclosure is not all-or-none")
			}
			selfViewByEvent[event] = selfViewPresent
		}
		previous = cursor
	}
	if err := validateTypedScanCursorBoundary(response, after, summaries); err != nil {
		return err
	}
	if response.HasMore && compareScanCursor(response.NextCursor, after) <= 0 {
		return fmt.Errorf("typed has_more response did not advance")
	}
	return nil
}

func validateTypedScanCursorBoundary(response *privacytypes.QueryPrivacyScanResponse, after *privacytypes.PrivacyScanCursorV1, summaries map[string]*privacytypes.PrivacyScanSummaryV2) error {
	if after == nil {
		after = &privacytypes.PrivacyScanCursorV1{}
	}
	from := after
	if len(response.Outputs) > 0 {
		last := response.Outputs[len(response.Outputs)-1]
		from = &privacytypes.PrivacyScanCursorV1{Height: last.Height, GlobalSequence: last.GlobalSequence, OutputIndex: last.OutputIndex}
		switch comparison := compareScanCursor(response.NextCursor, from); {
		case comparison < 0:
			return fmt.Errorf("typed next cursor precedes the final output")
		case comparison == 0:
			return nil
		}
	} else if compareScanCursor(response.NextCursor, from) <= 0 {
		return nil
	}

	if len(response.Outputs) > 0 {
		last := response.Outputs[len(response.Outputs)-1]
		lastSummary := summaries[fmt.Sprintf("%d/%d", last.Height, last.GlobalSequence)]
		if lastSummary == nil || last.OutputIndex+1 != lastSummary.OutputCount {
			return fmt.Errorf("typed next cursor advances past an incomplete output event")
		}
	}

	fromEvent := &privacytypes.PrivacyScanCursorV1{Height: from.Height, GlobalSequence: from.GlobalSequence}
	nextEvent := &privacytypes.PrivacyScanCursorV1{Height: response.NextCursor.Height, GlobalSequence: response.NextCursor.GlobalSequence}
	if response.NextCursor.OutputIndex != 0 || compareScanCursor(nextEvent, fromEvent) <= 0 {
		return fmt.Errorf("typed next cursor advance is not an event boundary")
	}
	nextSummary := summaries[fmt.Sprintf("%d/%d", response.NextCursor.Height, response.NextCursor.GlobalSequence)]
	if nextSummary == nil || nextSummary.OutputCount != 0 {
		return fmt.Errorf("typed next cursor advance lacks a zero-output summary")
	}
	for _, summary := range response.Summaries {
		cursor := &privacytypes.PrivacyScanCursorV1{Height: summary.Height, GlobalSequence: summary.GlobalSequence}
		if compareScanCursor(cursor, fromEvent) > 0 && compareScanCursor(cursor, nextEvent) <= 0 && summary.OutputCount != 0 {
			return fmt.Errorf("typed next cursor skips an output-bearing summary")
		}
	}
	return nil
}

func compareScanCursor(a, b *privacytypes.PrivacyScanCursorV1) int {
	if a.Height != b.Height {
		if a.Height < b.Height {
			return -1
		}
		return 1
	}
	if a.GlobalSequence != b.GlobalSequence {
		if a.GlobalSequence < b.GlobalSequence {
			return -1
		}
		return 1
	}
	if a.OutputIndex < b.OutputIndex {
		return -1
	}
	if a.OutputIndex > b.OutputIndex {
		return 1
	}
	return 0
}

func shouldFallbackFromScanEvents(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return false
	}
	if errors.Is(err, errUnsupportedScanEventsVersion) {
		return true
	}
	switch status.Code(err) {
	case codes.Unimplemented, codes.NotFound, codes.Unavailable:
		return true
	}
	message := strings.ToLower(err.Error())
	return strings.Contains(message, "scan events querier is required")
}

func syncNewNotesFromScanEvents(
	ctx context.Context,
	source PrivacyScanEventSource,
	observer SyncObserver,
	rootSeed []byte,
	spendScalar *privacycrypto.SecretScalar,
	viewScalar *privacycrypto.SecretScalar,
	wallet *LocalWalletData,
	pageLimit int,
	scanOptions processOptions,
) (int, bool, error) {
	newNotes := 0
	walletChanged := false
	afterHeight := wallet.LastHeight
	afterSequence := wallet.LastSequence

	for {
		if err := ctx.Err(); err != nil {
			return newNotes, walletChanged, err
		}
		response, err := source.ScanPrivacyEvents(ctx, afterHeight, afterSequence, pageLimit)
		if err != nil {
			return newNotes, walletChanged, fmt.Errorf("failed to scan privacy events: %w", err)
		}
		if response == nil {
			break
		}
		if err := validateScanEventsResponseVersions(response); err != nil {
			return newNotes, walletChanged, err
		}

		for _, event := range response.Events {
			found := processScanEventWithOptions(event, rootSeed, spendScalar, viewScalar, scanOptions)
			if len(found) == 0 {
				continue
			}

			wallet.Notes = append(wallet.Notes, found...)
			walletChanged = true
			newNotes += len(found)
			if observer != nil {
				observer.OnNotesFound(event.TxHashHex, len(found))
			}
		}

		if response.NextHeight == afterHeight && response.NextSequence == afterSequence {
			if response.HasMore {
				return newNotes, walletChanged, fmt.Errorf("scan events cursor did not advance")
			}
			break
		}
		afterHeight = response.NextHeight
		afterSequence = response.NextSequence
		if !response.HasMore {
			break
		}
	}

	return newNotes, walletChanged, nil
}

func validateScanEventsResponseVersions(response *privacytypes.QueryScanEventsResponse) error {
	if response == nil {
		return nil
	}
	if response.ScanFormatVersion != privacytypes.ScanFormatVersion {
		return fmt.Errorf("%w: scan_format_version got %d expected %d", errUnsupportedScanEventsVersion, response.ScanFormatVersion, privacytypes.ScanFormatVersion)
	}
	if response.ViewTagVersion != privacytypes.ViewTagVersion {
		return fmt.Errorf("%w: view_tag_version got %d expected %d", errUnsupportedScanEventsVersion, response.ViewTagVersion, privacytypes.ViewTagVersion)
	}
	return nil
}

func syncNewNotesFromTxSearch(
	ctx context.Context,
	source PrivacyTxSource,
	observer SyncObserver,
	rootSeed []byte,
	spendScalar *privacycrypto.SecretScalar,
	viewScalar *privacycrypto.SecretScalar,
	wallet *LocalWalletData,
	pageLimit int,
	scanOptions processOptions,
) (int, bool, error) {
	newNotes := 0
	walletChanged := false
	page := 1
	for {
		if err := ctx.Err(); err != nil {
			return newNotes, walletChanged, err
		}
		txs, err := source.SearchPrivacyTxs(ctx, wallet.LastHeight, page, pageLimit)
		if err != nil {
			return 0, false, fmt.Errorf("failed to search txs: %w", err)
		}
		if len(txs) == 0 {
			break
		}

		for _, txRes := range txs {
			found := processTxWithOptions(txRes, rootSeed, spendScalar, viewScalar, scanOptions)
			if len(found) == 0 {
				continue
			}

			wallet.Notes = append(wallet.Notes, found...)
			walletChanged = true
			newNotes += len(found)
			if observer != nil {
				observer.OnNotesFound(fmt.Sprintf("%X", txRes.Hash), len(found))
			}
		}

		if len(txs) < pageLimit {
			break
		}
		page++
	}

	return newNotes, walletChanged, nil
}

func markSpentStatuses(ctx context.Context, checker NullifierUsageChecker, notes []SecretFoundNote) (bool, error) {
	nullifiers := uniqueNullifiers(notes)
	for _, note := range notes {
		if strings.TrimSpace(note.Nullifier) == "" {
			return false, fmt.Errorf("wallet note has no nullifier")
		}
	}
	if len(nullifiers) == 0 {
		return false, nil
	}

	var statuses map[string]bool
	if batchChecker, ok := checker.(BatchNullifierUsageChecker); ok {
		if batch, err := batchChecker.CheckNullifiersUsed(ctx, nullifiers); err == nil && allNullifierStatusesPresent(nullifiers, batch) {
			statuses = batch
		}
	}
	if statuses == nil {
		statuses = make(map[string]bool, len(nullifiers))
		for _, nullifier := range nullifiers {
			if err := ctx.Err(); err != nil {
				return false, err
			}
			used, err := checker.CheckNullifierUsed(ctx, nullifier)
			if err != nil {
				return false, fmt.Errorf("failed to verify wallet note spend status: %w", err)
			}
			statuses[nullifier] = used
		}
	}

	changed := false
	for i := range notes {
		// An older node can report false for a spend already seen on this history.
		used := notes[i].IsSpent || statuses[strings.ToLower(strings.TrimSpace(notes[i].Nullifier))]
		changed = changed || notes[i].IsSpent != used
		notes[i].IsSpent = used
	}
	return changed, nil
}

func allNullifierStatusesPresent(nullifiers []string, usedByNullifier map[string]bool) bool {
	for _, nullifier := range nullifiers {
		if _, ok := usedByNullifier[strings.ToLower(strings.TrimSpace(nullifier))]; !ok {
			return false
		}
	}
	return true
}

func uniqueNullifiers(notes []SecretFoundNote) []string {
	seen := make(map[string]struct{}, len(notes))
	nullifiers := make([]string, 0, len(notes))
	for _, note := range notes {
		nullifier := strings.ToLower(strings.TrimSpace(note.Nullifier))
		if nullifier == "" {
			continue
		}
		if _, ok := seen[nullifier]; ok {
			continue
		}
		seen[nullifier] = struct{}{}
		nullifiers = append(nullifiers, nullifier)
	}
	return nullifiers
}

package trustmesh

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/oklog/ulid/v2"
	"github.com/pkg/errors"
)

// LedgerService manages the Merkle ledger for Proof-of-Delivery
type LedgerService struct {
	db     *pgxpool.Pool
	logger *slog.Logger
}

// NewLedgerService creates a new ledger service
func NewLedgerService(db *pgxpool.Pool, logger *slog.Logger) *LedgerService {
	return &LedgerService{
		db:     db,
		logger: logger.With("component", "ledger"),
	}
}

// RecordDelivery creates a PoD receipt for a delivery attempt
func (ls *LedgerService) RecordDelivery(ctx context.Context, deliveryID, tenantID, endpointID, eventID string, status string, responseCode *int, responseBody *string, headers map[string]string, attempts int, region, classification string) (*PoDReceipt, error) {
	receipt := &PoDReceipt{
		ReceiptID:      ulid.Make().String(),
		DeliveryID:     deliveryID,
		TenantID:       tenantID,
		EndpointID:     endpointID,
		EventID:        eventID,
		Status:         status,
		ResponseCode:   responseCode,
		ResponseBody:   responseBody,
		Headers:        headers,
		Attempts:       attempts,
		Region:         region,
		Classification: classification,
		CreatedAt:      time.Now(),
	}

	// Insert receipt into pending pool
	query := `
		INSERT INTO pod_receipts (
			receipt_id, delivery_id, tenant_id, endpoint_id, event_id,
			status, response_code, response_body, headers_json, attempts,
			region, classification, created_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13)`

	_, err := ls.db.Exec(ctx, query,
		receipt.ReceiptID, receipt.DeliveryID, receipt.TenantID,
		receipt.EndpointID, receipt.EventID, receipt.Status,
		receipt.ResponseCode, receipt.ResponseBody, receipt.Headers,
		receipt.Attempts, receipt.Region, receipt.Classification,
		receipt.CreatedAt,
	)

	if err != nil {
		return nil, errors.Wrap(err, "failed to insert receipt")
	}

	ls.logger.Debug("recorded delivery receipt",
		"receipt_id", receipt.ReceiptID,
		"delivery_id", deliveryID,
		"status", status)

	return receipt, nil
}

// StartBlockSealer runs the periodic block sealing process
func (ls *LedgerService) StartBlockSealer(ctx context.Context) {
	ticker := time.NewTicker(30 * time.Second) // Seal blocks every 30 seconds
	defer ticker.Stop()

	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := ls.sealPendingBlocks(ctx); err != nil {
				ls.logger.Error("failed to seal blocks", "error", err)
			}
		}
	}
}

// sealPendingBlocks seals pending receipts into Merkle blocks
func (ls *LedgerService) sealPendingBlocks(ctx context.Context) error {
	// Get tenants with pending receipts
	tenants, err := ls.getTenantsWithPendingReceipts(ctx)
	if err != nil {
		return err
	}

	for _, tenantID := range tenants {
		if err := ls.sealTenantBlock(ctx, tenantID); err != nil {
			ls.logger.Error("failed to seal tenant block",
				"tenant_id", tenantID,
				"error", err)
			continue
		}
	}

	return nil
}

// sealTenantBlock creates a new Merkle block for a tenant
func (ls *LedgerService) sealTenantBlock(ctx context.Context, tenantID string) error {
	// Get pending receipts for this tenant
	receipts, err := ls.getPendingReceipts(ctx, tenantID)
	if err != nil {
		return err
	}

	if len(receipts) == 0 {
		return nil // No pending receipts
	}

	// Get previous block hash
	previousHash, err := ls.getLatestBlockHash(ctx, tenantID)
	if err != nil {
		return err
	}

	// Get next block height
	blockHeight, err := ls.getNextBlockHeight(ctx, tenantID)
	if err != nil {
		return err
	}

	// Build Merkle tree and calculate root
	merkleRoot, proofs, err := ls.buildMerkleTree(receipts)
	if err != nil {
		return err
	}

	// Create block
	block := &MerkleBlock{
		BlockHash:    ls.calculateBlockHash(blockHeight, previousHash, merkleRoot, time.Now()),
		BlockHeight:  blockHeight,
		PreviousHash: previousHash,
		MerkleRoot:   merkleRoot,
		ReceiptCount: len(receipts),
		TenantID:     tenantID,
		Timestamp:    time.Now(),
		SealedBy:     "ledger-service",
		Signature:    "", // TODO: Implement signing
		Nonce:        ulid.Make().String(),
		CreatedAt:    time.Now(),
	}

	// Start transaction
	tx, err := ls.db.Begin(ctx)
	if err != nil {
		return errors.Wrap(err, "failed to start transaction")
	}
	defer tx.Rollback(ctx)

	// Insert block
	blockQuery := `
		INSERT INTO merkle_blocks (
			block_hash, block_height, previous_hash, merkle_root,
			receipt_count, tenant_id, timestamp, sealed_by,
			signature, nonce, created_at
		) VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11)`

	_, err = tx.Exec(ctx, blockQuery,
		block.BlockHash, block.BlockHeight, block.PreviousHash,
		block.MerkleRoot, block.ReceiptCount, block.TenantID,
		block.Timestamp, block.SealedBy, block.Signature,
		block.Nonce, block.CreatedAt,
	)

	if err != nil {
		return errors.Wrap(err, "failed to insert block")
	}

	// Update receipts with block info and proofs
	for i, receipt := range receipts {
		updateQuery := `
			UPDATE pod_receipts 
			SET block_hash = $1, block_height = $2, merkle_root = $3,
			    inclusion_proof = $4, leaf_index = $5, sealed_at = NOW()
			WHERE receipt_id = $6`

		_, err = tx.Exec(ctx, updateQuery,
			block.BlockHash, block.BlockHeight, block.MerkleRoot,
			proofs[i], i, receipt.ReceiptID,
		)

		if err != nil {
			return errors.Wrap(err, "failed to update receipt")
		}
	}

	// Commit transaction
	if err := tx.Commit(ctx); err != nil {
		return errors.Wrap(err, "failed to commit transaction")
	}

	ls.logger.Info("sealed Merkle block",
		"tenant_id", tenantID,
		"block_height", blockHeight,
		"receipt_count", len(receipts),
		"merkle_root", merkleRoot)

	return nil
}

// GetReceipt retrieves a PoD receipt with inclusion proof
func (ls *LedgerService) GetReceipt(ctx context.Context, receiptID string) (*PoDReceipt, error) {
	query := `
		SELECT receipt_id, delivery_id, tenant_id, endpoint_id, event_id,
		       block_hash, block_height, merkle_root, inclusion_proof, leaf_index,
		       status, response_code, response_body, headers_json, attempts,
		       region, classification, retention_until,
		       created_at, sealed_at
		FROM pod_receipts
		WHERE receipt_id = $1`

	var receipt PoDReceipt
	err := ls.db.QueryRow(ctx, query, receiptID).Scan(
		&receipt.ReceiptID, &receipt.DeliveryID, &receipt.TenantID,
		&receipt.EndpointID, &receipt.EventID, &receipt.BlockHash,
		&receipt.BlockHeight, &receipt.MerkleRoot, &receipt.InclusionProof,
		&receipt.LeafIndex, &receipt.Status, &receipt.ResponseCode,
		&receipt.ResponseBody, &receipt.Headers, &receipt.Attempts,
		&receipt.Region, &receipt.Classification, &receipt.RetentionUntil,
		&receipt.CreatedAt, &receipt.SealedAt,
	)

	if err != nil {
		return nil, errors.Wrap(err, "failed to get receipt")
	}

	return &receipt, nil
}

// VerifyReceipt verifies a receipt's inclusion in the Merkle tree
func (ls *LedgerService) VerifyReceipt(ctx context.Context, receiptID string) (bool, error) {
	receipt, err := ls.GetReceipt(ctx, receiptID)
	if err != nil {
		return false, err
	}

	if receipt.SealedAt == nil {
		return false, errors.New("receipt not sealed yet")
	}

	// Verify inclusion proof
	return ls.verifyInclusionProof(
		receipt.ReceiptID,
		receipt.MerkleRoot,
		receipt.InclusionProof,
		receipt.LeafIndex,
	), nil
}

// Helper methods

func (ls *LedgerService) getTenantsWithPendingReceipts(ctx context.Context) ([]string, error) {
	query := `
		SELECT DISTINCT tenant_id 
		FROM pod_receipts 
		WHERE sealed_at IS NULL
		AND created_at < NOW() - INTERVAL '10 seconds'` // Batch delay

	rows, err := ls.db.Query(ctx, query)
	if err != nil {
		return nil, errors.Wrap(err, "failed to get tenants")
	}
	defer rows.Close()

	var tenants []string
	for rows.Next() {
		var tenantID string
		if err := rows.Scan(&tenantID); err != nil {
			return nil, errors.Wrap(err, "failed to scan tenant")
		}
		tenants = append(tenants, tenantID)
	}

	return tenants, nil
}

func (ls *LedgerService) getPendingReceipts(ctx context.Context, tenantID string) ([]*PoDReceipt, error) {
	query := `
		SELECT receipt_id, delivery_id, endpoint_id, event_id,
		       status, response_code, response_body, headers_json,
		       attempts, region, classification, created_at
		FROM pod_receipts
		WHERE tenant_id = $1 AND sealed_at IS NULL
		ORDER BY created_at
		LIMIT 1000` // Max receipts per block

	rows, err := ls.db.Query(ctx, query, tenantID)
	if err != nil {
		return nil, errors.Wrap(err, "failed to get pending receipts")
	}
	defer rows.Close()

	var receipts []*PoDReceipt
	for rows.Next() {
		var receipt PoDReceipt
		receipt.TenantID = tenantID

		err := rows.Scan(
			&receipt.ReceiptID, &receipt.DeliveryID, &receipt.EndpointID,
			&receipt.EventID, &receipt.Status, &receipt.ResponseCode,
			&receipt.ResponseBody, &receipt.Headers, &receipt.Attempts,
			&receipt.Region, &receipt.Classification, &receipt.CreatedAt,
		)

		if err != nil {
			return nil, errors.Wrap(err, "failed to scan receipt")
		}

		receipts = append(receipts, &receipt)
	}

	return receipts, nil
}

func (ls *LedgerService) getLatestBlockHash(ctx context.Context, tenantID string) (string, error) {
	query := `
		SELECT block_hash 
		FROM merkle_blocks 
		WHERE tenant_id = $1 
		ORDER BY block_height DESC 
		LIMIT 1`

	var blockHash string
	err := ls.db.QueryRow(ctx, query, tenantID).Scan(&blockHash)
	if err != nil {
		if err.Error() == "no rows in result set" {
			return "genesis", nil // Genesis block
		}
		return "", errors.Wrap(err, "failed to get latest block hash")
	}

	return blockHash, nil
}

func (ls *LedgerService) getNextBlockHeight(ctx context.Context, tenantID string) (int64, error) {
	query := `
		SELECT COALESCE(MAX(block_height), 0) + 1
		FROM merkle_blocks 
		WHERE tenant_id = $1`

	var height int64
	err := ls.db.QueryRow(ctx, query, tenantID).Scan(&height)
	if err != nil {
		return 0, errors.Wrap(err, "failed to get next block height")
	}

	return height, nil
}

func (ls *LedgerService) buildMerkleTree(receipts []*PoDReceipt) (string, [][]string, error) {
	if len(receipts) == 0 {
		return "", nil, errors.New("no receipts to build tree")
	}

	// Create leaf hashes
	leaves := make([]string, len(receipts))
	for i, receipt := range receipts {
		leaves[i] = ls.hashReceipt(receipt)
	}

	// Build tree bottom-up
	currentLevel := leaves
	proofs := make([][]string, len(receipts))

	// Initialize proofs
	for i := range proofs {
		proofs[i] = []string{}
	}

	levelIndex := 0
	for len(currentLevel) > 1 {
		nextLevel := []string{}

		// Pair up nodes and hash them
		for i := 0; i < len(currentLevel); i += 2 {
			left := currentLevel[i]
			var right string
			if i+1 < len(currentLevel) {
				right = currentLevel[i+1]
			} else {
				right = left // Odd number, duplicate last
			}

			// Add to proofs for leaves that need this sibling
			if levelIndex == 0 {
				// First level - add siblings to leaf proofs
				if i < len(proofs) {
					proofs[i] = append(proofs[i], right)
				}
				if i+1 < len(proofs) {
					proofs[i+1] = append(proofs[i+1], left)
				}
			}

			parentHash := ls.hashPair(left, right)
			nextLevel = append(nextLevel, parentHash)
		}

		currentLevel = nextLevel
		levelIndex++
	}

	// Root is the last remaining hash
	merkleRoot := currentLevel[0]

	return merkleRoot, proofs, nil
}

func (ls *LedgerService) hashReceipt(receipt *PoDReceipt) string {
	// Create deterministic hash of receipt
	data := fmt.Sprintf("%s:%s:%s:%s:%s:%d",
		receipt.ReceiptID, receipt.DeliveryID, receipt.EventID,
		receipt.Status, receipt.Region, receipt.CreatedAt.Unix())

	hash := sha256.Sum256([]byte(data))
	return hex.EncodeToString(hash[:])
}

func (ls *LedgerService) hashPair(left, right string) string {
	data := left + right
	hash := sha256.Sum256([]byte(data))
	return hex.EncodeToString(hash[:])
}

func (ls *LedgerService) calculateBlockHash(height int64, previousHash, merkleRoot string, timestamp time.Time) string {
	data := fmt.Sprintf("%d:%s:%s:%d", height, previousHash, merkleRoot, timestamp.Unix())
	hash := sha256.Sum256([]byte(data))
	return hex.EncodeToString(hash[:])
}

func (ls *LedgerService) verifyInclusionProof(receiptID, merkleRoot string, proof []string, leafIndex int) bool {
	// Verify that the receipt is included in the Merkle tree
	currentHash := ls.hashReceipt(&PoDReceipt{ReceiptID: receiptID})
	currentIndex := leafIndex

	for _, sibling := range proof {
		if currentIndex%2 == 0 {
			// We're on the left, sibling on the right
			currentHash = ls.hashPair(currentHash, sibling)
		} else {
			// We're on the right, sibling on the left
			currentHash = ls.hashPair(sibling, currentHash)
		}
		currentIndex = currentIndex / 2
	}

	return currentHash == merkleRoot
}
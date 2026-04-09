package main

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/nats-io/nats.go"
)

// ScenarioC demonstrates VettID's organizational vault with per-operator attribution.
// Each operator has their own cryptographic NATS connection to the org vault.
// Credentials never leave the Nitro Enclave. Every query is attributed to a specific
// operator with a stated purpose. Full HIPAA-compliant audit trail.
type ScenarioC struct {
	connManager *ConnectionManager
	orgVaultID  string
}

// NewScenarioC creates a new Scenario C handler.
func NewScenarioC(connManager *ConnectionManager, orgVaultID string) *ScenarioC {
	return &ScenarioC{
		connManager: connManager,
		orgVaultID:  orgVaultID,
	}
}

// Lookup performs a patient lookup through the VettID org vault credential proxy.
func (s *ScenarioC) Lookup(ctx context.Context, req *LookupRequest) (*LookupResponse, error) {
	start := time.Now()

	if req.Purpose == "" {
		return &LookupResponse{
			Success:  false,
			Scenario: "c",
			Error:    "purpose is required for VettID lookups",
			Metadata: s.metadata(time.Since(start).Milliseconds(), ""),
		}, nil
	}

	// Get operator's NATS connection
	operatorConn, err := s.connManager.GetConnection(req.OperatorEmail)
	if err != nil {
		return &LookupResponse{
			Success:  false,
			Scenario: "c",
			Error:    fmt.Sprintf("operator not connected: %s", req.OperatorEmail),
			Metadata: s.metadata(time.Since(start).Milliseconds(), ""),
		}, nil
	}

	// Build the proxy query request (matches org-vault-manager's ProxyQueryRequest)
	proxyReq := map[string]interface{}{
		"credential_id": "healthcorp-db-primary",
		"query":         "SELECT mrn, first_name, last_name, date_of_birth, ssn_last4, insurance_id, insurance_provider, primary_physician, last_visit, diagnosis_codes, medications, blood_type, allergies, department FROM patients WHERE mrn = $1",
		"query_params":  []interface{}{req.MRN},
		"purpose":       req.Purpose,
		"resource_type": "patient_record",
		"resource_id":   req.MRN,
	}

	reqBytes, err := json.Marshal(proxyReq)
	if err != nil {
		return &LookupResponse{
			Success:  false,
			Scenario: "c",
			Error:    "failed to build request",
			Metadata: s.metadata(time.Since(start).Milliseconds(), ""),
		}, nil
	}

	// SECURITY: Encrypt the request payload with the operator's connection key.
	// The org vault decrypts it using the same HKDF-derived key.
	if len(operatorConn.connectionKey) == 0 {
		return &LookupResponse{
			Success:  false,
			Scenario: "c",
			Error:    "operator has no connection key (not connected?)",
			Metadata: s.metadata(time.Since(start).Milliseconds(), ""),
		}, nil
	}

	ciphertext, err := encryptXChaCha20(operatorConn.connectionKey, reqBytes)
	if err != nil {
		return &LookupResponse{
			Success:  false,
			Scenario: "c",
			Error:    "encrypt failed: " + err.Error(),
			Metadata: s.metadata(time.Since(start).Milliseconds(), ""),
		}, nil
	}

	envelope := map[string]interface{}{
		"connection_id": operatorConn.ConnectionID,
		"ciphertext":    ciphertext,
	}
	envelopeBytes, _ := json.Marshal(envelope)

	// Send via shared NATS connection, attributed to operator via connection_id in subject
	// Subject: OrgSpace.{guid}.fromOperator.{connectionID}.credential.proxy
	subject := fmt.Sprintf("OrgSpace.%s.fromOperator.%s.credential.proxy",
		s.orgVaultID, operatorConn.ConnectionID)

	msg, err := s.connManager.NATSConn().RequestWithContext(ctx, subject, envelopeBytes)
	if err != nil {
		if err == nats.ErrTimeout || err == context.DeadlineExceeded {
			return &LookupResponse{
				Success:  false,
				Scenario: "c",
				Error:    "org vault request timed out",
				Metadata: s.metadata(time.Since(start).Milliseconds(), ""),
			}, nil
		}
		return &LookupResponse{
			Success:  false,
			Scenario: "c",
			Error:    fmt.Sprintf("org vault request failed: %s", err.Error()),
			Metadata: s.metadata(time.Since(start).Milliseconds(), ""),
		}, nil
	}

	// SECURITY: Decrypt the response envelope with the same connection key
	var respEnvelope struct {
		ConnectionID string `json:"connection_id"`
		Ciphertext   []byte `json:"ciphertext"`
	}
	if err := json.Unmarshal(msg.Data, &respEnvelope); err != nil {
		return &LookupResponse{
			Success:  false,
			Scenario: "c",
			Error:    "failed to parse response envelope",
			Metadata: s.metadata(time.Since(start).Milliseconds(), ""),
		}, nil
	}

	plaintext, err := decryptXChaCha20(operatorConn.connectionKey, respEnvelope.Ciphertext)
	if err != nil {
		return &LookupResponse{
			Success:  false,
			Scenario: "c",
			Error:    "decrypt response failed: " + err.Error(),
			Metadata: s.metadata(time.Since(start).Milliseconds(), ""),
		}, nil
	}

	// Parse the decrypted org vault response
	var vaultResp struct {
		Success  bool            `json:"success"`
		Results  json.RawMessage `json:"results"`
		Columns  []string        `json:"columns"`
		RowCount int             `json:"row_count"`
		AuditID  string          `json:"audit_id"`
		Error    string          `json:"error,omitempty"`
	}
	if err := json.Unmarshal(plaintext, &vaultResp); err != nil {
		return &LookupResponse{
			Success:  false,
			Scenario: "c",
			Error:    "failed to parse vault response",
			Metadata: s.metadata(time.Since(start).Milliseconds(), ""),
		}, nil
	}

	durationMs := time.Since(start).Milliseconds()

	if !vaultResp.Success {
		return &LookupResponse{
			Success:  false,
			Scenario: "c",
			Error:    vaultResp.Error,
			Metadata: s.metadata(durationMs, vaultResp.AuditID),
		}, nil
	}

	// Parse the first row as a PatientRecord
	var rows []json.RawMessage
	if err := json.Unmarshal(vaultResp.Results, &rows); err != nil || len(rows) == 0 {
		return &LookupResponse{
			Success:  false,
			Scenario: "c",
			Error:    "patient not found",
			Metadata: s.metadata(durationMs, vaultResp.AuditID),
		}, nil
	}

	var patient PatientRecord
	if err := json.Unmarshal(rows[0], &patient); err != nil {
		return &LookupResponse{
			Success:  false,
			Scenario: "c",
			Error:    "failed to parse patient record",
			Metadata: s.metadata(durationMs, vaultResp.AuditID),
		}, nil
	}

	return &LookupResponse{
		Success:  true,
		Scenario: "c",
		Patient:  &patient,
		Metadata: s.metadata(durationMs, vaultResp.AuditID),
	}, nil
}

func (s *ScenarioC) metadata(durationMs int64, auditID string) *LookupMetadata {
	return &LookupMetadata{
		CredentialLifetime: "per-request (JIT)",
		CredentialType:     "enclave credential proxy",
		Attribution:        "per-operator cryptographic identity",
		AuditLevel:         "full_hipaa_compliant",
		DurationMs:         durationMs,
		AuditID:            auditID,
	}
}

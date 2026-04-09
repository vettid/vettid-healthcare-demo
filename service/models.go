package main

import (
	"encoding/json"
	"time"
)

// --- Patient Record ---

// PatientRecord represents a patient in the demo database.
type PatientRecord struct {
	MRN               string   `json:"mrn"`
	FirstName         string   `json:"first_name"`
	LastName          string   `json:"last_name"`
	DateOfBirth       string   `json:"date_of_birth"`
	SSNLast4          string   `json:"ssn_last4"`
	InsuranceID       string   `json:"insurance_id"`
	InsuranceProvider string   `json:"insurance_provider"`
	PrimaryPhysician  string   `json:"primary_physician"`
	LastVisit         string   `json:"last_visit"`
	DiagnosisCodes    []string `json:"diagnosis_codes"`
	Medications       []string `json:"medications"`
	BloodType         string   `json:"blood_type"`
	Allergies         []string `json:"allergies"`
	Department        string   `json:"department"`
}

// --- API Types ---

// LookupRequest is the request body for POST /api/lookup.
type LookupRequest struct {
	Scenario      string `json:"scenario"`       // "a", "b", "c"
	MRN           string `json:"mrn"`
	OperatorEmail string `json:"operator_email"`
	Purpose       string `json:"purpose,omitempty"` // Required for Scenario C
}

// LookupResponse is the response from a patient lookup.
type LookupResponse struct {
	Success  bool            `json:"success"`
	Scenario string          `json:"scenario"`
	Patient  *PatientRecord  `json:"patient,omitempty"`
	Metadata *LookupMetadata `json:"metadata"`
	Error    string          `json:"error,omitempty"`
}

// LookupMetadata describes the security properties of the lookup.
type LookupMetadata struct {
	CredentialLifetime string `json:"credential_lifetime"` // "forever", "15m", "per_request"
	CredentialType     string `json:"credential_type"`     // ".env static", "IAM token", "enclave proxy"
	Attribution        string `json:"attribution"`         // "none", "role:healthcorp_iam", "alice@healthcorp.dev"
	AuditLevel         string `json:"audit_level"`         // "none", "cloudtrail_role_level", "full_hipaa_compliant"
	DurationMs         int64  `json:"duration_ms"`
	AuditID            string `json:"audit_id,omitempty"` // Only for Scenario C
}

// --- Admin API Types ---

// ProvisionRequest is the request body for POST /api/admin/provision.
type ProvisionRequest struct {
	CredentialID string            `json:"credential_id"`
	Label        string            `json:"label"`
	DBHost       string            `json:"db_host"`
	DBPort       int               `json:"db_port"`
	DBName       string            `json:"db_name"`
	DBUser       string            `json:"db_user"`
	DBPassword   string            `json:"db_password"`
	DBSSLMode    string            `json:"db_ssl_mode"`
	AccessPolicy json.RawMessage   `json:"access_policy,omitempty"`
}

// InviteRequest is the request body for POST /api/admin/invite.
type InviteRequest struct {
	OperatorEmail string `json:"operator_email"`
	OperatorRole  string `json:"operator_role"`
}

// RevokeRequest is the request body for POST /api/admin/revoke.
type RevokeRequest struct {
	ConnectionID string `json:"connection_id"`
	Reason       string `json:"reason,omitempty"`
}

// --- Breach Simulation ---

// BreachResponse shows the blast radius for each scenario.
type BreachResponse struct {
	ScenarioA BreachResult `json:"scenario_a"`
	ScenarioB BreachResult `json:"scenario_b"`
	ScenarioC BreachResult `json:"scenario_c"`
}

// BreachResult describes what an attacker gets in each scenario.
type BreachResult struct {
	CredentialsExposed bool     `json:"credentials_exposed"`
	CredentialDetails  string   `json:"credential_details"`
	DataAtRisk         string   `json:"data_at_risk"`
	Attribution        string   `json:"attribution"`
	DetectionTime      string   `json:"detection_time"`
	RecoverySteps      []string `json:"recovery_steps"`
}

// --- Operator ---

// DemoOperator represents a hardcoded demo operator.
type DemoOperator struct {
	Email string `json:"email"`
	Role  string `json:"role"`
	Name  string `json:"name"`
}

// DemoOperators are the hardcoded operators for the demo.
var DemoOperators = []DemoOperator{
	{Email: "alice@healthcorp.dev", Role: "billing", Name: "Alice Chen"},
	{Email: "bob@healthcorp.dev", Role: "physician", Name: "Dr. Bob Martinez"},
	{Email: "carol@healthcorp.dev", Role: "admin", Name: "Carol Washington"},
	{Email: "mallory@healthcorp.dev", Role: "contractor", Name: "Mallory Drake"},
}

// --- Audit Event (mirrors org-vault-manager's OrgAuditEvent) ---

// AuditEvent is the audit event received from the org vault via NATS.
type AuditEvent struct {
	EventID       string `json:"event_id"`
	Timestamp     int64  `json:"timestamp"`
	OrgVaultID    string `json:"org_vault_id"`
	ConnectionID  string `json:"connection_id"`
	OperatorEmail string `json:"operator_email"`
	OperatorRole  string `json:"operator_role"`
	Action        string `json:"action"`
	CredentialID  string `json:"credential_id,omitempty"`
	ResourceType  string `json:"resource_type,omitempty"`
	ResourceID    string `json:"resource_id,omitempty"`
	Purpose       string `json:"purpose,omitempty"`
	Outcome       string `json:"outcome"`
	DurationMs    int64  `json:"duration_ms,omitempty"`
	RowCount      int    `json:"row_count,omitempty"`
}

// AuditEventWithTime adds a formatted time to the audit event for display.
type AuditEventWithTime struct {
	AuditEvent
	FormattedTime string `json:"formatted_time"`
}

// FormatTime formats the timestamp for display.
func (e *AuditEvent) FormatTime() string {
	return time.UnixMilli(e.Timestamp).Format("15:04:05")
}

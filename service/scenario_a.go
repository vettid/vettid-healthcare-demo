package main

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/joho/godotenv"
)

// ScenarioA demonstrates the .env static credentials anti-pattern.
// Credentials are loaded from a .env file at startup and held in memory forever.
// No audit trail. No operator attribution. No rotation.
type ScenarioA struct {
	connString string
	envFile    string
}

// NewScenarioA creates a new Scenario A handler.
func NewScenarioA(envFile string) (*ScenarioA, error) {
	if err := godotenv.Load(envFile); err != nil {
		return nil, fmt.Errorf("failed to load %s: %w", envFile, err)
	}

	host := os.Getenv("DB_HOST")
	port := os.Getenv("DB_PORT")
	name := os.Getenv("DB_NAME")
	user := os.Getenv("DB_USER")
	pass := os.Getenv("DB_PASS")
	sslmode := os.Getenv("DB_SSLMODE")

	if host == "" || user == "" || pass == "" {
		return nil, fmt.Errorf("missing required DB_HOST, DB_USER, or DB_PASS in %s", envFile)
	}
	if port == "" {
		port = "5432"
	}
	if sslmode == "" {
		sslmode = "require"
	}

	connString := fmt.Sprintf("host=%s port=%s dbname=%s user=%s password=%s sslmode=%s",
		host, port, name, user, pass, sslmode)

	return &ScenarioA{
		connString: connString,
		envFile:    envFile,
	}, nil
}

// Lookup performs a patient lookup using static .env credentials.
func (s *ScenarioA) Lookup(ctx context.Context, mrn string) (*LookupResponse, error) {
	start := time.Now()

	conn, err := pgx.Connect(ctx, s.connString)
	if err != nil {
		return &LookupResponse{
			Success:  false,
			Scenario: "a",
			Error:    "database connection failed",
			Metadata: s.metadata(time.Since(start).Milliseconds()),
		}, nil
	}
	defer conn.Close(ctx)

	patient, err := queryPatient(ctx, conn, mrn)
	durationMs := time.Since(start).Milliseconds()

	if err != nil {
		return &LookupResponse{
			Success:  false,
			Scenario: "a",
			Error:    "patient not found",
			Metadata: s.metadata(durationMs),
		}, nil
	}

	return &LookupResponse{
		Success:  true,
		Scenario: "a",
		Patient:  patient,
		Metadata: s.metadata(durationMs),
	}, nil
}

func (s *ScenarioA) metadata(durationMs int64) *LookupMetadata {
	return &LookupMetadata{
		CredentialLifetime: "forever",
		CredentialType:     ".env static password",
		Attribution:        "none",
		AuditLevel:         "none",
		DurationMs:         durationMs,
	}
}

// GetExposedCredentials returns what an attacker would see if they got the .env file.
func (s *ScenarioA) GetExposedCredentials() map[string]string {
	return map[string]string{
		"DB_HOST":    os.Getenv("DB_HOST"),
		"DB_PORT":    os.Getenv("DB_PORT"),
		"DB_NAME":    os.Getenv("DB_NAME"),
		"DB_USER":    os.Getenv("DB_USER"),
		"DB_PASS":    os.Getenv("DB_PASS"),
		"DB_SSLMODE": os.Getenv("DB_SSLMODE"),
	}
}

// queryPatient executes the patient lookup query.
// Shared by Scenarios A and B (both connect directly to PostgreSQL).
func queryPatient(ctx context.Context, conn *pgx.Conn, mrn string) (*PatientRecord, error) {
	var p PatientRecord
	err := conn.QueryRow(ctx, `
		SELECT mrn, first_name, last_name, date_of_birth, ssn_last4,
		       insurance_id, insurance_provider, primary_physician, last_visit,
		       diagnosis_codes, medications, blood_type, allergies, department
		FROM patients WHERE mrn = $1
	`, mrn).Scan(
		&p.MRN, &p.FirstName, &p.LastName, &p.DateOfBirth, &p.SSNLast4,
		&p.InsuranceID, &p.InsuranceProvider, &p.PrimaryPhysician, &p.LastVisit,
		&p.DiagnosisCodes, &p.Medications, &p.BloodType, &p.Allergies, &p.Department,
	)
	if err != nil {
		return nil, err
	}
	return &p, nil
}

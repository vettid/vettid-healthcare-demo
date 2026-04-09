package main

import (
	"context"
	"fmt"
	"time"

	"github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/feature/rds/auth"
	"github.com/jackc/pgx/v5"
)

// ScenarioB demonstrates AWS IAM Role with RDS IAM token authentication.
// Tokens are valid for 15 minutes and tied to an IAM role (not an individual user).
// CloudTrail shows the role ARN but cannot attribute queries to a specific human.
type ScenarioB struct {
	region  string
	host    string
	port    string
	dbName  string
	iamUser string
}

// NewScenarioB creates a new Scenario B handler.
func NewScenarioB(region, host, port, dbName, iamUser string) *ScenarioB {
	if port == "" {
		port = "5432"
	}
	return &ScenarioB{
		region:  region,
		host:    host,
		port:    port,
		dbName:  dbName,
		iamUser: iamUser,
	}
}

// Lookup performs a patient lookup using an IAM-authenticated RDS connection.
func (s *ScenarioB) Lookup(ctx context.Context, mrn string) (*LookupResponse, error) {
	start := time.Now()

	// Generate RDS IAM auth token (valid for 15 minutes)
	cfg, err := config.LoadDefaultConfig(ctx, config.WithRegion(s.region))
	if err != nil {
		return &LookupResponse{
			Success:  false,
			Scenario: "b",
			Error:    "failed to load AWS config: " + err.Error(),
			Metadata: s.metadata(time.Since(start).Milliseconds()),
		}, nil
	}

	endpoint := fmt.Sprintf("%s:%s", s.host, s.port)
	token, err := auth.BuildAuthToken(ctx, endpoint, s.region, s.iamUser, cfg.Credentials)
	if err != nil {
		return &LookupResponse{
			Success:  false,
			Scenario: "b",
			Error:    "failed to generate IAM token: " + err.Error(),
			Metadata: s.metadata(time.Since(start).Milliseconds()),
		}, nil
	}

	// Connect using IAM token as password
	connString := fmt.Sprintf("host=%s port=%s dbname=%s user=%s password=%s sslmode=require",
		s.host, s.port, s.dbName, s.iamUser, token)

	conn, err := pgx.Connect(ctx, connString)
	if err != nil {
		return &LookupResponse{
			Success:  false,
			Scenario: "b",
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
			Scenario: "b",
			Error:    "patient not found",
			Metadata: s.metadata(durationMs),
		}, nil
	}

	return &LookupResponse{
		Success:  true,
		Scenario: "b",
		Patient:  patient,
		Metadata: s.metadata(durationMs),
	}, nil
}

func (s *ScenarioB) metadata(durationMs int64) *LookupMetadata {
	return &LookupMetadata{
		CredentialLifetime: "15 minutes",
		CredentialType:     "RDS IAM token",
		Attribution:        fmt.Sprintf("role:%s (which human? unknown)", s.iamUser),
		AuditLevel:         "cloudtrail_role_level",
		DurationMs:         durationMs,
	}
}

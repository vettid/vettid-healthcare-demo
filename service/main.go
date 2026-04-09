package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"sort"
	"sync"
	"syscall"
	"time"

	awsconfig "github.com/aws/aws-sdk-go-v2/config"
	"github.com/aws/aws-sdk-go-v2/service/secretsmanager"
	"github.com/nats-io/nats.go"
)

// Config holds the demo service configuration.
type Config struct {
	Port               string
	DevMode            bool
	EnvFile            string
	Region             string
	DBHost             string
	DBPort             string
	DBName             string
	IAMUser            string
	OrgVaultID         string
	NATSUrl            string
	NATSCreds          string
	NATSCredsSecretArn string // If set, fetch creds from Secrets Manager
}

// DemoService is the main service handling all three scenarios.
type DemoService struct {
	config      *Config
	scenarioA   *ScenarioA
	scenarioB   *ScenarioB
	scenarioC   *ScenarioC
	connManager *ConnectionManager
	auditLog    *AuditLog
	natsConn    *nats.Conn
}

// AuditLog collects audit events from the org vault via NATS for the live panel.
type AuditLog struct {
	events []AuditEvent
	mu     sync.RWMutex
}

func (al *AuditLog) Add(event AuditEvent) {
	al.mu.Lock()
	defer al.mu.Unlock()
	al.events = append(al.events, event)
	if len(al.events) > 500 {
		al.events = al.events[len(al.events)-500:]
	}
}

func (al *AuditLog) Since(timestamp int64) []AuditEvent {
	al.mu.RLock()
	defer al.mu.RUnlock()
	var result []AuditEvent
	for _, e := range al.events {
		if e.Timestamp > timestamp {
			result = append(result, e)
		}
	}
	// Sort by timestamp ascending (oldest first)
	sort.Slice(result, func(i, j int) bool {
		return result[i].Timestamp < result[j].Timestamp
	})
	return result
}

func main() {
	cfg := &Config{}
	flag.StringVar(&cfg.Port, "port", "8080", "HTTP port")
	flag.BoolVar(&cfg.DevMode, "dev-mode", false, "Development mode (relaxed checks)")
	flag.StringVar(&cfg.EnvFile, "env-file", ".env.demo", "Path to .env file for Scenario A")
	flag.StringVar(&cfg.Region, "region", "us-east-1", "AWS region")
	flag.StringVar(&cfg.DBHost, "db-host", "", "RDS host for Scenario B")
	flag.StringVar(&cfg.DBPort, "db-port", "5432", "RDS port")
	flag.StringVar(&cfg.DBName, "db-name", "healthcorp", "Database name")
	flag.StringVar(&cfg.IAMUser, "iam-user", "healthcorp_iam", "IAM DB user for Scenario B")
	flag.StringVar(&cfg.OrgVaultID, "org-vault-id", "", "Org vault GUID for Scenario C")
	flag.StringVar(&cfg.NATSUrl, "nats-url", "tls://nats.vettid.dev:4222", "NATS server URL")
	flag.StringVar(&cfg.NATSCreds, "nats-creds", "", "Path to NATS credentials file")
	flag.StringVar(&cfg.NATSCredsSecretArn, "nats-creds-secret-arn", "", "AWS Secrets Manager ARN for NATS creds (overrides --nats-creds)")
	flag.Parse()

	// Allow env var overrides for ECS task environment
	if v := os.Getenv("NATS_URL"); v != "" {
		cfg.NATSUrl = v
	}
	if v := os.Getenv("NATS_CREDS_SECRET_ARN"); v != "" {
		cfg.NATSCredsSecretArn = v
	}
	if v := os.Getenv("ORG_VAULT_ID"); v != "" {
		cfg.OrgVaultID = v
	}
	if v := os.Getenv("DB_HOST"); v != "" {
		cfg.DBHost = v
	}
	if v := os.Getenv("AWS_REGION"); v != "" {
		cfg.Region = v
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	svc, err := NewDemoService(ctx, cfg)
	if err != nil {
		log.Fatalf("Failed to initialize demo service: %v", err)
	}
	defer svc.Close()

	mux := http.NewServeMux()
	svc.RegisterRoutes(mux)

	server := &http.Server{
		Addr:         ":" + cfg.Port,
		Handler:      corsMiddleware(mux),
		ReadTimeout:  30 * time.Second,
		WriteTimeout: 30 * time.Second,
	}

	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, syscall.SIGINT, syscall.SIGTERM)

	go func() {
		<-sigChan
		log.Println("Shutting down...")
		cancel()
		server.Shutdown(context.Background())
	}()

	log.Printf("HealthCorp demo service starting on :%s", cfg.Port)
	if err := server.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("Server error: %v", err)
	}
}

// NewDemoService creates the demo service with all three scenarios.
func NewDemoService(ctx context.Context, cfg *Config) (*DemoService, error) {
	svc := &DemoService{
		config:   cfg,
		auditLog: &AuditLog{events: make([]AuditEvent, 0)},
	}

	// Scenario A: .env static credentials
	scenarioA, err := NewScenarioA(cfg.EnvFile)
	if err != nil {
		log.Printf("Warning: Scenario A unavailable: %v", err)
	} else {
		svc.scenarioA = scenarioA
	}

	// Scenario B: IAM token auth
	if cfg.DBHost != "" {
		svc.scenarioB = NewScenarioB(cfg.Region, cfg.DBHost, cfg.DBPort, cfg.DBName, cfg.IAMUser)
	} else {
		log.Printf("Warning: Scenario B unavailable (no --db-host)")
	}

	// Scenario C: VettID org vault — requires NATS connection
	if cfg.OrgVaultID != "" {
		// Fetch creds from Secrets Manager if configured
		if cfg.NATSCredsSecretArn != "" {
			credsPath, err := fetchNATSCredsFromSecretsManager(ctx, cfg.Region, cfg.NATSCredsSecretArn)
			if err != nil {
				log.Printf("Warning: Failed to fetch NATS creds from Secrets Manager: %v", err)
			} else {
				cfg.NATSCreds = credsPath
				log.Printf("NATS creds loaded from Secrets Manager")
			}
		}

		opts := []nats.Option{
			nats.Name("healthcorp-demo-service"),
			nats.MaxReconnects(-1),
			nats.ReconnectWait(2 * time.Second),
		}
		if cfg.NATSCreds != "" {
			opts = append(opts, nats.UserCredentials(cfg.NATSCreds))
		}

		nc, err := nats.Connect(cfg.NATSUrl, opts...)
		if err != nil {
			log.Printf("Warning: Failed to connect to NATS, Scenario C unavailable: %v", err)
		} else {
			svc.natsConn = nc
			svc.connManager = NewConnectionManager(nc, cfg.OrgVaultID)
			svc.scenarioC = NewScenarioC(svc.connManager, cfg.OrgVaultID)
			log.Printf("Connected to NATS at %s", cfg.NATSUrl)

			// Subscribe to org vault audit events
			if err := svc.subscribeAuditEvents(); err != nil {
				log.Printf("Warning: Failed to subscribe to audit events: %v", err)
			}
		}
	} else {
		log.Printf("Warning: Scenario C unavailable (no --org-vault-id)")
	}

	return svc, nil
}

// subscribeAuditEvents subscribes to the org vault's audit event stream.
func (svc *DemoService) subscribeAuditEvents() error {
	subject := fmt.Sprintf("OrgAudit.%s.event", svc.config.OrgVaultID)

	_, err := svc.natsConn.Subscribe(subject, func(msg *nats.Msg) {
		var event AuditEvent
		if err := json.Unmarshal(msg.Data, &event); err != nil {
			log.Printf("Failed to parse audit event: %v", err)
			return
		}
		svc.auditLog.Add(event)
	})
	if err != nil {
		return fmt.Errorf("failed to subscribe to %s: %w", subject, err)
	}

	log.Printf("Subscribed to audit events: %s", subject)
	return nil
}

// Close shuts down the service.
func (svc *DemoService) Close() {
	if svc.connManager != nil {
		svc.connManager.Close()
	}
}

// RegisterRoutes registers all HTTP routes.
func (svc *DemoService) RegisterRoutes(mux *http.ServeMux) {
	mux.HandleFunc("/api/lookup", svc.handleLookup)
	mux.HandleFunc("/api/audit", svc.handleAudit)
	mux.HandleFunc("/api/credentials", svc.handleCredentials)
	mux.HandleFunc("/api/breach", svc.handleBreach)
	mux.HandleFunc("/api/operators", svc.handleOperators)
	mux.HandleFunc("/api/admin/provision", svc.handleAdminProvision)
	mux.HandleFunc("/api/admin/invite", svc.handleAdminInvite)
	mux.HandleFunc("/api/admin/revoke", svc.handleAdminRevoke)
	mux.HandleFunc("/api/admin/operators", svc.handleAdminOperators)
	mux.HandleFunc("/api/patient/access-history", svc.handlePatientAccessHistory)
	mux.HandleFunc("/health", svc.handleHealth)
}

// --- Lookup Handler ---

func (svc *DemoService) handleLookup(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}

	var req LookupRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request"})
		return
	}

	if req.MRN == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "mrn is required"})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	var resp *LookupResponse
	var err error

	switch req.Scenario {
	case "a":
		if svc.scenarioA == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "Scenario A not configured"})
			return
		}
		resp, err = svc.scenarioA.Lookup(ctx, req.MRN)

	case "b":
		if svc.scenarioB == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "Scenario B not configured"})
			return
		}
		resp, err = svc.scenarioB.Lookup(ctx, req.MRN)

	case "c":
		if svc.scenarioC == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "Scenario C not configured"})
			return
		}
		if req.OperatorEmail == "" {
			writeJSON(w, http.StatusBadRequest, map[string]string{"error": "operator_email required for Scenario C"})
			return
		}
		resp, err = svc.scenarioC.Lookup(ctx, &req)

	default:
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "scenario must be 'a', 'b', or 'c'"})
		return
	}

	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	writeJSON(w, http.StatusOK, resp)
}

// --- Audit Handler ---

func (svc *DemoService) handleAudit(w http.ResponseWriter, r *http.Request) {
	sinceStr := r.URL.Query().Get("since")
	var since int64
	if sinceStr != "" {
		fmt.Sscanf(sinceStr, "%d", &since)
	}

	events := svc.auditLog.Since(since)
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"success": true,
		"events":  events,
		"count":   len(events),
	})
}

// --- Credentials Handler ---

func (svc *DemoService) handleCredentials(w http.ResponseWriter, r *http.Request) {
	result := map[string]interface{}{
		"scenario_a": map[string]interface{}{
			"type":     ".env file",
			"lifetime": "forever",
			"exposed":  true,
		},
		"scenario_b": map[string]interface{}{
			"type":     "IAM token",
			"lifetime": "15 minutes",
			"exposed":  false,
		},
		"scenario_c": map[string]interface{}{
			"type":     "enclave credential proxy",
			"lifetime": "per-request",
			"exposed":  false,
		},
	}

	if svc.scenarioA != nil {
		result["scenario_a"].(map[string]interface{})["credentials"] = svc.scenarioA.GetExposedCredentials()
	}

	writeJSON(w, http.StatusOK, result)
}

// --- Breach Simulator ---

func (svc *DemoService) handleBreach(w http.ResponseWriter, r *http.Request) {
	resp := BreachResponse{
		ScenarioA: BreachResult{
			CredentialsExposed: true,
			CredentialDetails:  "DB_PASS=SuperSecret123! — plaintext in .env file, in process memory, in container filesystem",
			DataAtRisk:         "All patient records — full database access with no restrictions",
			Attribution:        "None — no audit trail exists, cannot determine who accessed what",
			DetectionTime:      "Unknown — no monitoring or alerting in place",
			RecoverySteps: []string{
				"Rotate all database credentials immediately",
				"Audit every patient record manually (impossible to determine which were accessed)",
				"File HIPAA breach notification for ALL patients (assume full exposure)",
				"Engage forensics team to determine attack timeline",
			},
		},
		ScenarioB: BreachResult{
			CredentialsExposed: false,
			CredentialDetails:  "IAM token expired after 15 minutes — but attacker had access during that window",
			DataAtRisk:         "All records accessible by the IAM role during the token's lifetime",
			Attribution:        "IAM role: healthcorp_iam — which human operator? Unknown. CloudTrail shows the role, not the person.",
			DetectionTime:      "Hours to days — requires CloudTrail log analysis to detect anomalous patterns",
			RecoverySteps: []string{
				"Revoke the IAM role's database access",
				"Analyze CloudTrail logs for the token's 15-minute window",
				"Cannot determine which specific operator was compromised",
				"File HIPAA breach notification for all patients accessed by this role",
			},
		},
		ScenarioC: BreachResult{
			CredentialsExposed: false,
			CredentialDetails:  "Credentials never left the Nitro Enclave — attacker has NO database credentials to steal",
			DataAtRisk:         "Zero standing access — no credentials exist outside the enclave",
			Attribution:        "Full per-operator audit trail: alice@healthcorp.dev accessed MRN-12345 at 14:32:07 for billing_inquiry",
			DetectionTime:      "Real-time — anomaly detection on audit stream, instant alerts",
			RecoverySteps: []string{
				"Revoke the specific operator's VettID connection (instant, one click)",
				"Exact list of every record accessed, by whom, for what purpose",
				"Targeted HIPAA notification ONLY for confirmed affected patients",
				"Complete forensic timeline available from enclave-signed audit log",
			},
		},
	}

	writeJSON(w, http.StatusOK, resp)
}

// --- Operator Handlers ---

func (svc *DemoService) handleOperators(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"operators": DemoOperators,
	})
}

// --- Admin Handlers ---

func (svc *DemoService) handleAdminProvision(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	if svc.connManager == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "org vault not connected"})
		return
	}

	var req ProvisionRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request"})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	credID, err := svc.connManager.ProvisionCredential(ctx, &req)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	writeJSON(w, http.StatusOK, map[string]interface{}{
		"success":       true,
		"credential_id": credID,
	})
}

func (svc *DemoService) handleAdminInvite(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	if svc.connManager == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "org vault not connected"})
		return
	}

	var req InviteRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request"})
		return
	}
	if req.OperatorEmail == "" || req.OperatorRole == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "operator_email and operator_role required"})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	op, err := svc.connManager.InviteOperator(ctx, req.OperatorEmail, req.OperatorRole)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	writeJSON(w, http.StatusOK, map[string]interface{}{
		"success":  true,
		"operator": op,
	})
}

func (svc *DemoService) handleAdminRevoke(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		writeJSON(w, http.StatusMethodNotAllowed, map[string]string{"error": "method not allowed"})
		return
	}
	if svc.connManager == nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "org vault not connected"})
		return
	}

	var req RevokeRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request"})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	// The revoke API takes operator email, not connection_id
	// Look up by connection_id to find email
	var email string
	for _, op := range svc.connManager.ListOperators() {
		if op.ConnectionID == req.ConnectionID {
			email = op.Email
			break
		}
	}
	if email == "" {
		writeJSON(w, http.StatusNotFound, map[string]string{"error": "operator not found"})
		return
	}

	if err := svc.connManager.RevokeOperator(ctx, email, req.Reason); err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	writeJSON(w, http.StatusOK, map[string]interface{}{
		"success": true,
	})
}

func (svc *DemoService) handleAdminOperators(w http.ResponseWriter, r *http.Request) {
	if svc.connManager == nil {
		writeJSON(w, http.StatusOK, map[string]interface{}{"operators": []interface{}{}})
		return
	}

	writeJSON(w, http.StatusOK, map[string]interface{}{
		"operators": svc.connManager.ListOperators(),
	})
}

// --- Patient Access History ---

// handlePatientAccessHistory answers "who accessed my record?" queries.
// Calls the org vault's audit.transfer handler with a resource_id filter.
//
// In production, this would be invoked by the patient's own VettID user vault
// via a service vault connection (with the response encrypted to the patient's
// connection key). For the demo, the demo service queries directly and returns
// JSON to the Patient View panel.
func (svc *DemoService) handlePatientAccessHistory(w http.ResponseWriter, r *http.Request) {
	mrn := r.URL.Query().Get("mrn")
	if mrn == "" {
		writeJSON(w, http.StatusBadRequest, map[string]string{"error": "mrn is required"})
		return
	}
	if svc.natsConn == nil || svc.config.OrgVaultID == "" {
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "org vault not connected"})
		return
	}

	ctx, cancel := context.WithTimeout(r.Context(), 30*time.Second)
	defer cancel()

	// Build the audit.transfer request
	req := map[string]interface{}{
		"resource_id": mrn,
		"max_events":  50,
	}
	reqBytes, _ := json.Marshal(req)

	subject := fmt.Sprintf("OrgSpace.%s.audit.transfer", svc.config.OrgVaultID)
	msg, err := svc.natsConn.RequestWithContext(ctx, subject, reqBytes)
	if err != nil {
		writeJSON(w, http.StatusInternalServerError, map[string]string{"error": err.Error()})
		return
	}

	// Forward the response (already in the right format from the org vault)
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	w.Write(msg.Data)
}

// --- Health Check ---

func (svc *DemoService) handleHealth(w http.ResponseWriter, r *http.Request) {
	natsStatus := "disconnected"
	if svc.natsConn != nil && svc.natsConn.IsConnected() {
		natsStatus = "connected"
	}

	writeJSON(w, http.StatusOK, map[string]interface{}{
		"status":      "ok",
		"service":     "healthcorp-demo",
		"scenario_a":  svc.scenarioA != nil,
		"scenario_b":  svc.scenarioB != nil,
		"scenario_c":  svc.scenarioC != nil,
		"nats_status": natsStatus,
	})
}

// --- Middleware ---

func corsMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "Content-Type")
		if r.Method == "OPTIONS" {
			w.WriteHeader(http.StatusOK)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// --- Helpers ---

func writeJSON(w http.ResponseWriter, status int, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

// fetchNATSCredsFromSecretsManager fetches NATS credentials from AWS Secrets Manager
// and writes them to a temporary file. Returns the path to the temp file.
func fetchNATSCredsFromSecretsManager(ctx context.Context, region, secretArn string) (string, error) {
	awsCfg, err := awsconfig.LoadDefaultConfig(ctx, awsconfig.WithRegion(region))
	if err != nil {
		return "", fmt.Errorf("load AWS config: %w", err)
	}

	smClient := secretsmanager.NewFromConfig(awsCfg)
	result, err := smClient.GetSecretValue(ctx, &secretsmanager.GetSecretValueInput{
		SecretId: &secretArn,
	})
	if err != nil {
		return "", fmt.Errorf("get secret: %w", err)
	}

	if result.SecretString == nil {
		return "", fmt.Errorf("secret has no string value")
	}

	tmpFile, err := os.CreateTemp("", "nats-creds-*.creds")
	if err != nil {
		return "", fmt.Errorf("create temp file: %w", err)
	}
	if _, err := tmpFile.WriteString(*result.SecretString); err != nil {
		tmpFile.Close()
		return "", fmt.Errorf("write creds: %w", err)
	}
	if err := tmpFile.Close(); err != nil {
		return "", fmt.Errorf("close temp file: %w", err)
	}
	if err := os.Chmod(tmpFile.Name(), 0600); err != nil {
		return "", fmt.Errorf("chmod creds: %w", err)
	}

	return tmpFile.Name(), nil
}

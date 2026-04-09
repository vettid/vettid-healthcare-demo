-- HealthCorp Demo Patient Database
-- All data is ENTIRELY SYNTHETIC — no real patient information.

CREATE TABLE IF NOT EXISTS patients (
    mrn VARCHAR(20) PRIMARY KEY,
    first_name VARCHAR(100) NOT NULL,
    last_name VARCHAR(100) NOT NULL,
    date_of_birth DATE NOT NULL,
    ssn_last4 VARCHAR(4) NOT NULL,
    insurance_id VARCHAR(50) NOT NULL,
    insurance_provider VARCHAR(100) NOT NULL,
    primary_physician VARCHAR(100) NOT NULL,
    last_visit DATE NOT NULL,
    diagnosis_codes TEXT[] NOT NULL DEFAULT '{}',
    medications TEXT[] NOT NULL DEFAULT '{}',
    blood_type VARCHAR(5) NOT NULL,
    allergies TEXT[] NOT NULL DEFAULT '{}',
    department VARCHAR(50) NOT NULL,
    created_at TIMESTAMP DEFAULT NOW()
);

-- Create IAM-authenticated user for Scenario B
DO $$
BEGIN
    IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'healthcorp_iam') THEN
        CREATE USER healthcorp_iam;
        GRANT rds_iam TO healthcorp_iam;
    END IF;
END
$$;
GRANT SELECT ON patients TO healthcorp_iam;

-- Create standard user for Scenarios A and C
DO $$
BEGIN
    IF NOT EXISTS (SELECT FROM pg_roles WHERE rolname = 'healthcorp_admin') THEN
        CREATE USER healthcorp_admin WITH PASSWORD 'SuperSecret123!';
    END IF;
END
$$;
GRANT SELECT ON patients TO healthcorp_admin;

-- Insert synthetic patient records
INSERT INTO patients (mrn, first_name, last_name, date_of_birth, ssn_last4, insurance_id, insurance_provider, primary_physician, last_visit, diagnosis_codes, medications, blood_type, allergies, department)
VALUES
('MRN-10001', 'Sarah', 'Johnson', '1985-03-15', '4521', 'INS-BC-78432', 'BlueCross BlueShield', 'Dr. Emily Watson', '2026-03-28', ARRAY['E11.9','I10'], ARRAY['Metformin 500mg','Lisinopril 10mg'], 'A+', ARRAY['Penicillin'], 'Internal Medicine'),
('MRN-10002', 'Michael', 'Rivera', '1972-08-22', '8834', 'INS-AE-45201', 'Aetna', 'Dr. James Park', '2026-04-01', ARRAY['M54.5','G43.909'], ARRAY['Ibuprofen 400mg','Sumatriptan 50mg'], 'O+', ARRAY[]::TEXT[], 'Neurology'),
('MRN-10003', 'Jennifer', 'Wu', '1990-11-07', '2156', 'INS-UH-92103', 'UnitedHealthcare', 'Dr. Lisa Chen', '2026-03-15', ARRAY['J45.20'], ARRAY['Albuterol inhaler','Fluticasone 250mcg'], 'B+', ARRAY['Sulfa drugs','Latex'], 'Pulmonology'),
('MRN-10004', 'Robert', 'Thompson', '1968-01-30', '7743', 'INS-CI-33891', 'Cigna', 'Dr. Mark Anderson', '2026-04-03', ARRAY['I25.10','E78.5'], ARRAY['Atorvastatin 40mg','Aspirin 81mg','Metoprolol 50mg'], 'A-', ARRAY['Codeine'], 'Cardiology'),
('MRN-10005', 'Maria', 'Garcia', '1995-06-12', '3398', 'INS-KP-67234', 'Kaiser Permanente', 'Dr. Sarah Kim', '2026-03-20', ARRAY['F32.1'], ARRAY['Sertraline 100mg'], 'O-', ARRAY[]::TEXT[], 'Psychiatry'),
('MRN-10006', 'David', 'Okafor', '1980-04-18', '5567', 'INS-BC-11298', 'BlueCross BlueShield', 'Dr. Emily Watson', '2026-03-31', ARRAY['K21.0','K29.70'], ARRAY['Omeprazole 20mg'], 'B-', ARRAY['Shellfish'], 'Gastroenterology'),
('MRN-10007', 'Emily', 'Nguyen', '1988-09-25', '1142', 'INS-AE-78543', 'Aetna', 'Dr. Robert Lee', '2026-04-05', ARRAY['N39.0'], ARRAY['Trimethoprim 200mg'], 'AB+', ARRAY['Penicillin','Cephalosporins'], 'Urology'),
('MRN-10008', 'James', 'Patel', '1975-12-03', '9921', 'INS-UH-34567', 'UnitedHealthcare', 'Dr. James Park', '2026-03-25', ARRAY['M17.11','M79.3'], ARRAY['Naproxen 500mg','Acetaminophen 500mg'], 'A+', ARRAY[]::TEXT[], 'Orthopedics'),
('MRN-10009', 'Amanda', 'Brooks', '1992-02-14', '6678', 'INS-HM-89012', 'Humana', 'Dr. Lisa Chen', '2026-04-02', ARRAY['L40.0'], ARRAY['Methotrexate 15mg','Folic acid 1mg'], 'O+', ARRAY['NSAIDs'], 'Dermatology'),
('MRN-10010', 'William', 'Kim', '1963-07-19', '4455', 'INS-CI-56789', 'Cigna', 'Dr. Mark Anderson', '2026-03-18', ARRAY['E11.65','I10','E78.5'], ARRAY['Insulin glargine 20u','Metformin 1000mg','Amlodipine 5mg','Rosuvastatin 20mg'], 'B+', ARRAY[]::TEXT[], 'Endocrinology'),
('MRN-10011', 'Lisa', 'Fernandez', '1987-10-08', '8812', 'INS-KP-23456', 'Kaiser Permanente', 'Dr. Sarah Kim', '2026-04-04', ARRAY['G40.309'], ARRAY['Levetiracetam 500mg','Lamotrigine 100mg'], 'A-', ARRAY['Carbamazepine'], 'Neurology'),
('MRN-10012', 'Christopher', 'Dubois', '1978-05-27', '3376', 'INS-BC-90123', 'BlueCross BlueShield', 'Dr. Robert Lee', '2026-03-22', ARRAY['J44.1'], ARRAY['Tiotropium 18mcg','Budesonide/Formoterol'], 'O-', ARRAY[]::TEXT[], 'Pulmonology'),
('MRN-12345', 'Patricia', 'Morrison', '1982-08-11', '5543', 'INS-AE-12345', 'Aetna', 'Dr. Emily Watson', '2026-04-06', ARRAY['M81.0','M54.5'], ARRAY['Alendronate 70mg','Calcium 600mg','Vitamin D 1000IU'], 'AB-', ARRAY['Iodine'], 'Rheumatology'),
('MRN-10014', 'Daniel', 'Yamamoto', '1970-03-16', '2298', 'INS-UH-67890', 'UnitedHealthcare', 'Dr. James Park', '2026-03-29', ARRAY['H40.11X0'], ARRAY['Latanoprost 0.005%','Timolol 0.5%'], 'A+', ARRAY[]::TEXT[], 'Ophthalmology'),
('MRN-10015', 'Rachel', 'Singh', '1993-12-21', '7789', 'INS-HM-34567', 'Humana', 'Dr. Lisa Chen', '2026-04-01', ARRAY['N80.0'], ARRAY['Norethindrone 5mg'], 'B+', ARRAY['Latex'], 'Gynecology'),
('MRN-10016', 'Thomas', 'O''Brien', '1965-09-04', '1134', 'INS-CI-12345', 'Cigna', 'Dr. Mark Anderson', '2026-03-17', ARRAY['C61','N40.1'], ARRAY['Enzalutamide 160mg'], 'O+', ARRAY[]::TEXT[], 'Oncology'),
('MRN-10017', 'Samantha', 'Lee', '1998-01-09', '9956', 'INS-KP-89012', 'Kaiser Permanente', 'Dr. Sarah Kim', '2026-04-07', ARRAY['J06.9'], ARRAY[]::TEXT[], 'AB+', ARRAY['Amoxicillin'], 'General Practice'),
('MRN-10018', 'Kevin', 'Murphy', '1983-06-30', '4467', 'INS-BC-45678', 'BlueCross BlueShield', 'Dr. Robert Lee', '2026-03-24', ARRAY['F41.1','F32.0'], ARRAY['Escitalopram 10mg','Buspirone 15mg'], 'A-', ARRAY[]::TEXT[], 'Psychiatry'),
('MRN-10019', 'Nicole', 'Andersen', '1991-04-17', '6623', 'INS-AE-56789', 'Aetna', 'Dr. Emily Watson', '2026-04-03', ARRAY['O80'], ARRAY['Prenatal vitamins'], 'B-', ARRAY[]::TEXT[], 'Obstetrics'),
('MRN-10020', 'Andrew', 'Jackson', '1957-11-28', '8845', 'INS-MC-99001', 'Medicare', 'Dr. James Park', '2026-03-30', ARRAY['I48.91','I25.10','E11.9'], ARRAY['Apixaban 5mg','Metformin 500mg','Carvedilol 12.5mg','Lisinopril 20mg'], 'O+', ARRAY['ACE inhibitors note: tolerating lisinopril'], 'Cardiology')
ON CONFLICT (mrn) DO NOTHING;

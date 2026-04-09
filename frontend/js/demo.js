// VettID Healthcare Demo — Core Logic
// Handles patient lookups across all three scenarios

const API_BASE = window.location.hostname === 'localhost' || window.location.hostname === '127.0.0.1'
    ? `http://${window.location.hostname}:8080`
    : '/api';

async function lookupAll() {
    const mrn = document.getElementById('mrn-input').value.trim();
    const operator = document.getElementById('operator-select').value;
    const purpose = document.getElementById('purpose-select').value;

    if (!mrn) {
        alert('Please enter an MRN');
        return;
    }

    // Disable button during lookup
    const btn = document.getElementById('lookup-all-btn');
    btn.disabled = true;
    btn.textContent = 'Looking up...';

    // Show loading state
    ['a', 'b', 'c'].forEach(s => {
        document.getElementById(`result-${s}`).innerHTML = '<div class="result-loading">Querying...</div>';
        document.getElementById(`meta-${s}`).innerHTML = '';
    });

    // Fire all three lookups in parallel
    const lookups = [
        doLookup('a', mrn, operator, purpose),
        doLookup('b', mrn, operator, purpose),
        doLookup('c', mrn, operator, purpose),
    ];

    await Promise.allSettled(lookups);

    btn.disabled = false;
    btn.textContent = 'Look Up All Three';
}

async function doLookup(scenario, mrn, operator, purpose) {
    const body = {
        scenario: scenario,
        mrn: mrn,
        operator_email: operator,
        purpose: purpose,
    };

    try {
        const resp = await fetch(`${API_BASE}/api/lookup`, {
            method: 'POST',
            headers: { 'Content-Type': 'application/json' },
            body: JSON.stringify(body),
        });

        const data = await resp.json();
        renderResult(scenario, data);
        renderMeta(scenario, data.metadata);
    } catch (err) {
        document.getElementById(`result-${scenario}`).innerHTML =
            `<div class="result-error">Request failed: ${err.message}</div>`;
    }
}

function renderResult(scenario, data) {
    const el = document.getElementById(`result-${scenario}`);

    if (!data.success) {
        el.innerHTML = `<div class="result-error">${data.error || 'Lookup failed'}</div>`;
        return;
    }

    const p = data.patient;
    el.innerHTML = `
        <div class="result-patient">
            <div class="field"><span class="field-label">MRN</span><span class="field-value">${p.mrn}</span></div>
            <div class="field"><span class="field-label">Name</span><span class="field-value">${p.first_name} ${p.last_name}</span></div>
            <div class="field"><span class="field-label">DOB</span><span class="field-value">${p.date_of_birth}</span></div>
            <div class="field"><span class="field-label">SSN Last 4</span><span class="field-value">***${p.ssn_last4}</span></div>
            <div class="field"><span class="field-label">Insurance</span><span class="field-value">${p.insurance_provider} (${p.insurance_id})</span></div>
            <div class="field"><span class="field-label">Physician</span><span class="field-value">${p.primary_physician}</span></div>
            <div class="field"><span class="field-label">Blood Type</span><span class="field-value">${p.blood_type}</span></div>
            <div class="field"><span class="field-label">Allergies</span><span class="field-value">${p.allergies?.length ? p.allergies.join(', ') : 'None known'}</span></div>
            <div class="field"><span class="field-label">Diagnoses</span><span class="field-value">${p.diagnosis_codes?.join(', ') || 'None'}</span></div>
            <div class="field"><span class="field-label">Medications</span><span class="field-value">${p.medications?.join(', ') || 'None'}</span></div>
            <div class="field"><span class="field-label">Department</span><span class="field-value">${p.department}</span></div>
            <div class="field"><span class="field-label">Last Visit</span><span class="field-value">${p.last_visit}</span></div>
        </div>
    `;
}

function renderMeta(scenario, meta) {
    if (!meta) return;
    const el = document.getElementById(`meta-${scenario}`);

    const attrClass = meta.audit_level === 'none' ? 'meta-value-none'
        : meta.audit_level === 'cloudtrail_role_level' ? 'meta-value-partial'
        : 'meta-value-full';

    el.innerHTML = `
        <div class="meta-item">
            <span class="meta-label">Duration</span>
            <span>${meta.duration_ms}ms</span>
        </div>
        <div class="meta-item">
            <span class="meta-label">Credential</span>
            <span>${meta.credential_type} (${meta.credential_lifetime})</span>
        </div>
        <div class="meta-item">
            <span class="meta-label">Attribution</span>
            <span class="${attrClass}">${meta.attribution}</span>
        </div>
        <div class="meta-item">
            <span class="meta-label">Audit</span>
            <span class="${attrClass}">${meta.audit_level.replace(/_/g, ' ')}</span>
        </div>
        ${meta.audit_id ? `<div class="meta-item"><span class="meta-label">Audit ID</span><span style="color: var(--success)">${meta.audit_id.substring(0, 12)}...</span></div>` : ''}
    `;
}

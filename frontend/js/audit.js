// VettID Healthcare Demo — Live Audit Log
// Polls the demo service for audit events from Scenario C

let lastAuditTimestamp = 0;
let auditEventCount = 0;

async function pollAuditEvents() {
    try {
        const resp = await fetch(`${API_BASE}/api/audit?since=${lastAuditTimestamp}`);
        const data = await resp.json();

        if (data.events && data.events.length > 0) {
            const logEl = document.getElementById('audit-log');
            const emptyEl = logEl.querySelector('.audit-empty');
            if (emptyEl) emptyEl.remove();

            data.events.forEach(event => {
                const entry = document.createElement('div');
                entry.className = 'audit-entry';

                const time = new Date(event.timestamp).toLocaleTimeString('en-US', {
                    hour12: false, hour: '2-digit', minute: '2-digit', second: '2-digit'
                });

                const outcomeClass = event.outcome === 'success' ? 'audit-outcome-success' : 'audit-outcome-denied';
                const outcomeSymbol = event.outcome === 'success' ? '\u2713' : '\u2717';

                entry.innerHTML = `
                    <span class="audit-time">${time}</span>
                    <span class="audit-operator">${event.operator_email || 'system'}</span>
                    <span class="audit-resource">${event.resource_id || event.action}</span>
                    <span class="audit-purpose">${event.purpose || '-'}</span>
                    <span class="${outcomeClass}">${outcomeSymbol}</span>
                `;

                // Prepend (newest first)
                logEl.insertBefore(entry, logEl.firstChild);
                auditEventCount++;

                // Update last timestamp
                if (event.timestamp > lastAuditTimestamp) {
                    lastAuditTimestamp = event.timestamp;
                }
            });

            // Update count badge
            document.getElementById('audit-count').textContent = `${auditEventCount} events`;

            // Keep log manageable (remove old entries)
            while (logEl.children.length > 100) {
                logEl.removeChild(logEl.lastChild);
            }
        }
    } catch (err) {
        // Silently retry on next poll
    }
}

// Poll every 2 seconds
setInterval(pollAuditEvents, 2000);

// --- Patient View ---
// "Who accessed my record?" — calls the org vault's audit.transfer handler
// via the demo service /api/patient/access-history endpoint.
async function loadAccessHistory() {
    const mrn = document.getElementById('patient-mrn').value.trim();
    if (!mrn) return;

    const historyEl = document.getElementById('patient-history');
    historyEl.innerHTML = '<div class="patient-loading">Loading access history...</div>';

    try {
        const resp = await fetch(`${API_BASE}/api/patient/access-history?mrn=${encodeURIComponent(mrn)}`);
        const data = await resp.json();

        if (!data.success || !data.events || data.events.length === 0) {
            historyEl.innerHTML = `<div class="patient-empty">No access history found for ${mrn}</div>`;
            return;
        }

        const eventsHtml = data.events.map(e => {
            const time = new Date(e.timestamp).toLocaleString();
            const outcomeClass = e.outcome === 'success' ? 'success' : 'denied';
            return `
                <div class="patient-event">
                    <div class="patient-event-time">${time}</div>
                    <div class="patient-event-operator">${e.operator_email || 'unknown'}</div>
                    <div class="patient-event-purpose">${e.purpose || 'unspecified'}</div>
                    <div class="patient-event-outcome ${outcomeClass}">${e.outcome}</div>
                </div>
            `;
        }).join('');

        historyEl.innerHTML = `
            <div class="patient-info">
                <strong>${data.count}</strong> access events for <strong>${mrn}</strong>
                <span class="patient-info-meta">queried from VettID org vault audit log</span>
            </div>
            ${eventsHtml}
        `;
    } catch (err) {
        historyEl.innerHTML = `<div class="patient-error">Failed to load: ${err.message}</div>`;
    }
}

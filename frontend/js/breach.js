// VettID Healthcare Demo — Breach Simulator

async function simulateBreach() {
    const btn = document.getElementById('breach-btn');
    btn.disabled = true;
    btn.textContent = 'Simulating...';

    try {
        const resp = await fetch(`${API_BASE}/api/breach`, { method: 'POST' });
        const data = await resp.json();

        renderBreachCard('breach-a', 'A: .env Static', 'Catastrophic', data.scenario_a);
        renderBreachCard('breach-b', 'B: IAM Token', 'Limited but Blind', data.scenario_b);
        renderBreachCard('breach-c', 'C: VettID Org Vault', 'Contained', data.scenario_c);

        document.getElementById('breach-results').style.display = 'grid';
    } catch (err) {
        alert('Breach simulation failed: ' + err.message);
    }

    btn.disabled = false;
    btn.textContent = 'Simulate Breach';
}

function renderBreachCard(elementId, title, severity, result) {
    const el = document.getElementById(elementId);

    const recoveryItems = result.recovery_steps
        .map(step => `<li>${step}</li>`)
        .join('');

    el.innerHTML = `
        <h4>${title} \u2014 ${severity}</h4>
        <div class="detail">
            <span class="detail-label">Credentials exposed:</span>
            ${result.credentials_exposed ? '<span style="color: var(--danger)">YES</span>' : '<span style="color: var(--success)">NO</span>'}
        </div>
        <div class="detail">
            <span class="detail-label">Details:</span><br>
            ${result.credential_details}
        </div>
        <div class="detail">
            <span class="detail-label">Data at risk:</span><br>
            ${result.data_at_risk}
        </div>
        <div class="detail">
            <span class="detail-label">Attribution:</span><br>
            ${result.attribution}
        </div>
        <div class="detail">
            <span class="detail-label">Detection time:</span><br>
            ${result.detection_time}
        </div>
        <div class="detail">
            <span class="detail-label">Recovery steps:</span>
            <ul class="recovery-list">${recoveryItems}</ul>
        </div>
    `;
}

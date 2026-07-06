import json

with open('D:/Project/Go_project/unimap-v2/.audit-results/audit_raw.json/audit_report.json', 'r') as f:
    data = json.load(f)

security_findings = [f for f in data['findings'] if f.get('source_scanner') == 'security_scanner']
print(f'Security findings: {len(security_findings)}')
for f in security_findings:
    print(f"  [{f['severity']}] {f['file']}:{f.get('line', '?')} - {f['description']}")
    if f.get('code_snippet'):
        print(f"    Code: {f['code_snippet'][:120]}")
    print()

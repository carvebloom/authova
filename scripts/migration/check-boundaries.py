#!/usr/bin/env python3
"""Check repository-local dependencies without resolving other modules."""
from pathlib import Path
import re


ROOT = Path(__file__).resolve().parents[2]
MODULE = 'github.com/carvebloom/authova/'
IMPORT = re.compile(r'["`]' + re.escape(MODULE) + r'([^"`\n]+)["`]')
PERSISTENCE = ('internal/ent', 'internal/storage')
FORBIDDEN = {
    'internal/domain': PERSISTENCE + ('internal/ports', 'internal/application', 'internal/transport'),
    'internal/ports': PERSISTENCE + ('internal/application', 'internal/transport'),
    'internal/application': PERSISTENCE + ('internal/transport',),
    'internal/transport': PERSISTENCE,
    'contracts/sdk': ('internal',),
    'contracts/mcpquery': ('internal',),
    'console': ('internal',),
}


def crosses_boundary(folder, target):
    if folder == 'console' and target in ('internal/runtimehttp', 'internal/endpoint'):
        return False
    if folder in ('contracts/sdk', 'contracts/mcpquery', 'console'):
        if folder == 'console' and target.startswith('console/internal/'):
            return False
        if '/internal/' in target:
            return True
    return any(target == layer or target.startswith(layer + '/') for layer in FORBIDDEN[folder])


def main():
    violations = []
    for folder in FORBIDDEN:
        for path in sorted((ROOT / folder).rglob('*.go')):
            for target in IMPORT.findall(path.read_text(encoding='utf-8')):
                if crosses_boundary(folder, target):
                    violations.append(f'{path.relative_to(ROOT)}: {MODULE}{target}')
    if violations:
        raise SystemExit('\n'.join(violations))
    print('Domain, ports, application, transport, public SDK and Console boundaries verified.')


if __name__ == '__main__':
    main()

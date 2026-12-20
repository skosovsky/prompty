"""Measure the same host functions that the comparison tests invoke."""
import pathlib
import re

print('path lines calls id_writes remainder_transfers error_returns')
for path in sorted(pathlib.Path(__file__).parent.glob('*_path_test.go')):
    code = path.read_text().splitlines()
    start = next(i for i, line in enumerate(code) if line.startswith('func '))
    body = [line.strip() for line in code[start:] if line.strip() and not line.strip().startswith('//')]
    text = '\n'.join(body)
    # Count struct fields and explicit assignments, excluding equality checks.
    calls = text.count('toolsy.ToolCall{')
    ids = len(re.findall(r'\b(?:ToolCallID|CallID)\s*(?::|=(?!=))', text))
    ids += text.count('c.identity(call.ID,') - text.count('!= c.identity(call.ID,')
    # Each comparison admits exactly one action and has no residual batch to copy.
    transfers = len(re.findall(r'\b(?:remainder|remaining|pendingCalls)\s*(?::|=(?!=))|calls\[1:', text))
    failures = sum(line.startswith(('return nil, ', 'return "", ')) and not line.endswith(', nil') for line in body)
    print(path.name.removesuffix('_path_test.go'), len(body), calls, ids, transfers, failures)

import sys
from pathlib import Path

state = Path(sys.argv[1])
attempt = int(state.read_text()) + 1 if state.exists() else 1
state.write_text(str(attempt))
codes = [int(code) for code in sys.argv[2:]]
print(f"attempt {attempt}")
sys.exit(codes[min(attempt, len(codes)) - 1])

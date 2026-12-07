"""Run with Python from the Mango AI quality environment."""
from pathlib import Path
import sys
from mango_ai_quality.cli import main
if __name__ == '__main__':
    sys.exit(main(['--profile', str(Path(__file__).resolve().parents[1]/'tools'/'ai-quality.json'), *sys.argv[1:]]))

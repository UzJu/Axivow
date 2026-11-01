---
name: python-usage
description: Python CLI 示例
---

# Python Usage

```python
import argparse
from pathlib import Path

parser = argparse.ArgumentParser()
parser.add_argument("path")
args = parser.parse_args()
print(Path(args.path).read_text(encoding="utf-8"))
```

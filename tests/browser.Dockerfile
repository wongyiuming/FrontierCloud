# Development-only tools. No application code, credentials or browser profiles.
FROM debian:bookworm-slim
RUN apt-get update && apt-get install -y --no-install-recommends \
    ca-certificates chromium ffmpeg iproute2 libnss3-tools openssl python3-venv \
    && rm -rf /var/lib/apt/lists/*
RUN python3 -m venv /tools && /tools/bin/pip install --no-cache-dir playwright==1.57.0
ENV PATH=/tools/bin:$PATH

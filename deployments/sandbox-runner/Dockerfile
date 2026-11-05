# Pass fixed, approved base image digest and explicit CLI version at build time.
ARG BASE_IMAGE
FROM ${BASE_IMAGE}
ARG CLAUDE_CODE_VERSION
USER root
RUN test -n "$CLAUDE_CODE_VERSION" && npm install --global @anthropic-ai/claude-code@${CLAUDE_CODE_VERSION} && python3 --version
COPY model-relay.py /opt/axivow/model-relay.py
COPY collect.py /opt/axivow/collect.py
USER 1000:1000
WORKDIR /workspace
CMD ["sleep", "360"]

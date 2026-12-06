FROM grafana/k6:0.56.0

# The backend supplies a read-only, per-job script mount. The container has no
# Docker socket, credentials, or access to the backend configuration.
USER 12345:12345
WORKDIR /work
ENTRYPOINT ["k6"]

FROM grafana/k6:0.56.0

# The backend supplies a read-only, per-job script mount at /work and a per-job
# summary output mount at /out. The container has no Docker socket, credentials,
# or access to the backend configuration.
USER root
RUN mkdir -p /work /out && chown 12345:12345 /work /out
USER 12345:12345
WORKDIR /work
ENTRYPOINT ["k6"]

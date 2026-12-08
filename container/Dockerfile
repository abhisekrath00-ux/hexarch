# HexArch container image. Build from the repository root:
#   docker build -f container/Dockerfile -t hexarch:1.18.0 .
FROM golang:1.26-bookworm AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
RUN CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o /out/hexarch ./cmd/hexarch

FROM debian:bookworm-slim
RUN apt-get update \
 && apt-get install -y --no-install-recommends ca-certificates smartmontools sg3-utils tini postgresql-client libcap2-bin poppler-utils ffmpeg ntfs-3g \
 && rm -rf /var/lib/apt/lists/* \
 && groupadd --system --gid 10001 hexarch \
 && useradd --system --uid 10001 --gid hexarch --home /var/lib/hexarch --shell /usr/sbin/nologin hexarch \
 && mkdir -p /var/lib/hexarch /etc/hexarch /srv/hexarch/disks \
 && chown -R hexarch:hexarch /var/lib/hexarch /etc/hexarch
COPY --from=build /out/hexarch /usr/local/bin/hexarch
COPY container/entrypoint.sh /usr/local/bin/entrypoint.sh
COPY container/ha-disks.sh /usr/local/bin/hexarch-ha-disks
RUN chmod 0755 /usr/local/bin/entrypoint.sh /usr/local/bin/hexarch-ha-disks && setcap cap_net_bind_service=+ep /usr/local/bin/hexarch
ENV HEXARCH_CONFIG=/etc/hexarch/config.json
EXPOSE 8443 2222 2121 123/udp
VOLUME ["/var/lib/hexarch", "/etc/hexarch"]
# Runs as the unprivileged hexarch user. Archive disks are mounted by the HOST and
# bind-mounted under /srv/hexarch/disks (see docker-compose.yml); the container never mounts them.
USER 10001:10001
HEALTHCHECK --interval=30s --timeout=6s --start-period=40s --retries=3 CMD ["/usr/local/bin/hexarch", "healthcheck"]
ENTRYPOINT ["/usr/bin/tini", "--", "/usr/local/bin/entrypoint.sh"]
CMD ["serve"]

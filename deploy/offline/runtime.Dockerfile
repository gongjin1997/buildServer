ARG PG_IMAGE=swr-postgres:16.15-bookworm-arm64
FROM ${PG_IMAGE}
ARG RELEASE_ID
LABEL org.opencontainers.image.title="SWR Image Builder v4" org.opencontainers.image.version="$RELEASE_ID"
COPY docker /usr/local/bin/docker
COPY docker-buildx /usr/local/libexec/docker/cli-plugins/docker-buildx
COPY release/ /opt/swr-v4/release/
ENV BUILDER_HOST=0.0.0.0 BUILDER_PORT=18180 BUILDER_DATA_DIR=/var/lib/swr-v4 BUILDER_WEB_DIR=/opt/swr-v4/release/web/dist
WORKDIR /opt/swr-v4
EXPOSE 18180
ENTRYPOINT ["/opt/swr-v4/release/bin/swr-builder"]
CMD []

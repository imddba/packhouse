ARG BASE_IMAGE=maven:3.9-amazoncorretto-21-alpine
FROM ${BASE_IMAGE}
ARG BASE_IMAGE
LABEL packhouse.try.base=${BASE_IMAGE}
RUN if command -v apk >/dev/null; then apk add --no-cache bash curl; \
    elif ! command -v curl >/dev/null || ! command -v bash >/dev/null; then apt-get update && apt-get install -y --no-install-recommends bash curl && rm -rf /var/lib/apt/lists/*; fi

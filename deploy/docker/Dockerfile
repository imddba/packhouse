FROM node:26.13.1-alpine AS web
WORKDIR /src
RUN corepack enable && corepack prepare pnpm@12.29.0 --activate
COPY package.json pnpm-lock.yaml pnpm-workspace.yaml ./
COPY web/package.json web/package.json
RUN pnpm install --frozen-lockfile --filter @packhouse/web
COPY api api
COPY web web
RUN pnpm --dir web exec vite build && touch web/dist/.gitkeep

FROM golang:1.27.5-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download
COPY . .
COPY --from=web /src/web/dist web/dist
ARG VERSION=0.0.0-dev
ARG COMMIT=unknown
RUN CGO_ENABLED=0 go build -trimpath \
    -ldflags "-s -w -X example.com/packhouse/internal/buildinfo.Version=${VERSION} -X example.com/packhouse/internal/buildinfo.Commit=${COMMIT}" \
    -o /out/packhouse ./cmd/packhouse

FROM gcr.io/distroless/static-debian13:nonroot
COPY --from=build /out/packhouse /usr/local/bin/packhouse
EXPOSE 8080
USER nonroot:nonroot
ENTRYPOINT ["/usr/local/bin/packhouse"]
CMD ["serve"]

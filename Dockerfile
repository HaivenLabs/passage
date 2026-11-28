FROM golang:1.26-alpine@sha256:28d89ee9cc0ff9fec75c82ca201e6bf7fdf9a679d4b7b24dfa04f2bb766bb468 AS api-build
WORKDIR /src/backend
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend/ ./
RUN CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o /out/passage ./cmd/passage
RUN CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o /out/passage-migrate ./cmd/migrate

FROM alpine:3.22@sha256:14358309a308569c32bdc37e2e0e9694be33a9d99e68afb0f5ff33cc1f695dce AS api-runtime
RUN addgroup -S passage && adduser -S -G passage passage
COPY --from=api-build /out/passage /usr/local/bin/passage
USER passage
EXPOSE 8080
ENTRYPOINT ["/usr/local/bin/passage"]

FROM alpine:3.22@sha256:14358309a308569c32bdc37e2e0e9694be33a9d99e68afb0f5ff33cc1f695dce AS migrate-runtime
RUN addgroup -S passage && adduser -S -G passage passage
COPY --from=api-build /out/passage-migrate /usr/local/bin/passage-migrate
USER passage
ENTRYPOINT ["/usr/local/bin/passage-migrate"]

FROM node:22.23.2-alpine@sha256:c610fcdfb1d5b4740dd70c284ed3cb16bb857e0f7166196e36a5501df7a3aa32 AS hosted-deps
WORKDIR /src
RUN corepack enable
COPY package.json pnpm-lock.yaml pnpm-workspace.yaml ./
COPY apps/hosted/package.json ./apps/hosted/package.json
COPY packages/design-tokens/package.json ./packages/design-tokens/package.json
RUN pnpm install --frozen-lockfile --filter @haiven/passage-hosted...

FROM hosted-deps AS hosted-build
ARG NEXT_PUBLIC_PASSAGE_API_URL=
ARG NEXT_PUBLIC_HEARD_URL=http://localhost:3010
ARG NEXT_PUBLIC_QURL_URL=http://localhost:3000
ARG PASSAGE_API_INTERNAL_URL=http://passage:8080
ENV NEXT_PUBLIC_PASSAGE_API_URL=$NEXT_PUBLIC_PASSAGE_API_URL \
    NEXT_PUBLIC_HEARD_URL=$NEXT_PUBLIC_HEARD_URL \
    NEXT_PUBLIC_QURL_URL=$NEXT_PUBLIC_QURL_URL \
    PASSAGE_API_INTERNAL_URL=$PASSAGE_API_INTERNAL_URL
COPY packages/design-tokens ./packages/design-tokens
COPY apps/hosted/ ./apps/hosted/
RUN pnpm --filter @haiven/passage-hosted build

FROM node:22.23.2-alpine@sha256:c610fcdfb1d5b4740dd70c284ed3cb16bb857e0f7166196e36a5501df7a3aa32 AS hosted-runtime
WORKDIR /app
ENV NODE_ENV=production HOSTNAME=0.0.0.0 PORT=3020 PASSAGE_API_INTERNAL_URL=http://passage:8080
RUN corepack enable
COPY --from=hosted-build /src/package.json /src/pnpm-lock.yaml /src/pnpm-workspace.yaml ./
COPY --from=hosted-build /src/node_modules ./node_modules
COPY --from=hosted-build /src/apps/hosted ./apps/hosted
COPY --from=hosted-build /src/packages/design-tokens ./packages/design-tokens
EXPOSE 3020
CMD ["pnpm", "--filter", "@haiven/passage-hosted", "start"]

FROM node:26.13.1-alpine AS builder
WORKDIR /app
COPY package*.json ./
# The Insights package owns the react-grid-layout patch; postinstall (npm ci) applies it from there.
COPY packages/insights/package.json ./packages/insights/
COPY packages/insights/patches/ ./packages/insights/patches/
# The package's own postinstall (it patches only a standalone copy, so it exits at once here).
COPY packages/insights/scripts/apply-patch.mjs ./packages/insights/scripts/
RUN npm ci
COPY . .
RUN npm run build

FROM busybox:1.36 AS runner
WORKDIR /app
COPY --from=builder /app/out ./out
CMD ["httpd", "-f", "-p", "3000", "-h", "/app/out"]

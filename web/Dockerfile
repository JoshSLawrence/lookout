# The Lookout web image: nginx serves the static build and proxies /api to
# the API, so the browser sees a single origin.
#
# The build output is platform-independent, so the build stage always runs
# on the build host's platform.
FROM --platform=$BUILDPLATFORM node:26.15.1-trixie-slim@sha256:a74d637856659a6f5bb7e8e815a0c9c0be1901711ae0d0279c1e8a53e8d0c27e AS build
WORKDIR /src
COPY package.json pnpm-lock.yaml pnpm-workspace.yaml ./
# Install the pnpm version package.json pins in packageManager.
RUN npm install --global --no-fund --no-audit "$(node -p 'require("./package.json").packageManager')"
RUN --mount=type=cache,target=/root/.local/share/pnpm/store \
    pnpm install --frozen-lockfile
COPY . .
RUN pnpm build
# The licences of the production dependencies the build bundles.
RUN node scripts/third-party-notices.ts > THIRD_PARTY_NOTICES

FROM nginxinc/nginx-unprivileged:1.31.7-alpine@sha256:b5047b9b76845eac124358373c6852377c52e4b05834a47647e955dd91cb8f1e AS runtime
# The base image is rebuilt less often than Alpine publishes security
# fixes, so take the fixed packages at build time too. Dependabot proposes
# each new digest (.github/dependabot.yml). A cached layer would keep the
# packages of whenever it was first built, so a release runs this stage
# uncached (no-cache-filter: runtime), and CI's builds keep no layers; local
# builds may reuse it. Only this step runs as root; nginx runs as the base image's
# unprivileged user, 101.
USER root
RUN apk upgrade --no-cache
USER 101
# Where /api is proxied to. The nginx image substitutes it into the
# templates under /etc/nginx/templates when the container starts.
ENV LOOKOUT_API_UPSTREAM=http://api:8081
# The DNS server nginx resolves the upstream's name with, again every 10
# seconds, so a recreated API container is found at its new address.
# 127.0.0.11 is Docker's embedded DNS; set it to the cluster's elsewhere.
ENV LOOKOUT_DNS_RESOLVER=127.0.0.11
COPY nginx/default.conf.template /etc/nginx/templates/default.conf.template
COPY nginx/security-headers.conf /etc/nginx/snippets/security-headers.conf
COPY --from=build /src/dist /usr/share/nginx/html
COPY --from=build /src/THIRD_PARTY_NOTICES /usr/share/doc/lookout/THIRD_PARTY_NOTICES
EXPOSE 8080

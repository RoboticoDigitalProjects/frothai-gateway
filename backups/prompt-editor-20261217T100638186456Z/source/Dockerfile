FROM node:22-alpine@sha256:0a7108bf6c7bf5de370ffb1a3ed6be93d405b43ff159f681a8d18c0e2bc2e402
WORKDIR /app
RUN chown node:node /app
USER node
COPY --chown=node:node portal/package*.json ./
RUN npm ci
COPY --chown=node:node portal/ .
RUN node --test tests/prompt-payload.test.mjs && npm run build

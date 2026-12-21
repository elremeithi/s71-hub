FROM node:22-alpine
WORKDIR /app
COPY package.json ./
COPY src ./src
COPY public ./public
ENV NODE_ENV=production PORT=8484 DATA_DIR=/config
RUN mkdir -p /config
VOLUME /config
EXPOSE 8484
HEALTHCHECK --interval=60s --timeout=5s CMD wget -qO- http://127.0.0.1:8484/api/session >/dev/null || exit 1
CMD ["node", "src/server.js"]

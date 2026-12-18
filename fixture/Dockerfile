# Only the standard library is required by the isolated synthetic upstream.
FROM python:3.13-alpine@sha256:7984cf56ceaddebe4fefeb75d64000b9f45d8b77b11a09b24524da6cdc3af0c8
RUN apk upgrade --no-cache && rm -rf /usr/local/lib/python3.13/site-packages/* /usr/local/lib/python3.13/ensurepip /root/.cache
WORKDIR /app
COPY server.py /app/server.py
USER 65532:65532
HEALTHCHECK --interval=30s --timeout=5s CMD ["python", "-S", "-c", "import urllib.request; urllib.request.urlopen('http://127.0.0.1:8080/health', timeout=3).close()"]
CMD ["python", "-S", "/app/server.py"]

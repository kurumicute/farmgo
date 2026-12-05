# Migration 執行映像（2026-12-04）：只裝 alembic，從 Go 專案的 migrations/ 升級或降版資料庫。
# 映像內沒有 .env 或任何機密；DATABASE_URL 由 docker compose 的 env_file 帶入。用法見 deploy/docker-compose.migrate.yml。
FROM python:3.12-slim
ENV PYTHONDONTWRITEBYTECODE=1 PYTHONUNBUFFERED=1 PIP_NO_CACHE_DIR=1 PIP_DISABLE_PIP_VERSION_CHECK=1
WORKDIR /migrations
COPY requirements.txt ./
RUN pip install -r requirements.txt && useradd -u 10001 -M migrate
COPY alembic.ini env.py script.py.mako ./
COPY versions ./versions
USER migrate
ENTRYPOINT ["alembic", "-c", "/migrations/alembic.ini"]
# 預設升級到最新；也可以 run --rm migrate current／history／downgrade 0051
CMD ["upgrade", "head"]

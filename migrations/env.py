# Alembic 執行環境（2026-12-04 起由 Go 專案自己執行 Migration，不再依賴 Python 專案的 app 套件）。
#
# - 資料庫網址：程式化呼叫可用 config.attributes["database_url"]，否則讀環境變數 DATABASE_URL
#   （與 Go 版相同的 .env；postgresql+psycopg://、postgresql://、postgres:// 都可以）。
# - 不做 autogenerate（target_metadata = None）：新 Migration 一律手寫，資料表定義以 Go 版程式為準。
# - 每個 Migration 只用 alembic、sqlalchemy、json，不 import 任何專案程式。
import os
from logging.config import fileConfig

from alembic import context
from sqlalchemy import create_engine
from sqlalchemy.pool import NullPool

config = context.config
if config.config_file_name is not None and config.attributes.get("configure_logger", True):
    fileConfig(config.config_file_name)

target_metadata = None


def _database_url() -> str:
    url = config.attributes.get("database_url") or os.environ.get("DATABASE_URL", "")
    if not url:
        raise SystemExit("DATABASE_URL 未設定（請用 env_file 帶入 .env）")
    for prefix in ("postgresql://", "postgres://"):
        if url.startswith(prefix):
            return "postgresql+psycopg://" + url[len(prefix):]
    return url


def run_migrations_offline() -> None:
    context.configure(
        url=_database_url(),
        target_metadata=target_metadata,
        literal_binds=True,
        dialect_opts={"paramstyle": "named"},
    )
    with context.begin_transaction():
        context.run_migrations()


def run_migrations_online() -> None:
    engine = create_engine(_database_url(), poolclass=NullPool)
    try:
        with engine.connect() as connection:
            context.configure(connection=connection, target_metadata=target_metadata)
            with context.begin_transaction():
                context.run_migrations()
    finally:
        engine.dispose()


if context.is_offline_mode():
    run_migrations_offline()
else:
    run_migrations_online()

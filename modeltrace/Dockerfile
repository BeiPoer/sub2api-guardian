# ModelTrace is intentionally built as a separate image. Updating it does not
# require changing Guardian code or copying the upstream fingerprint bank into
# this repository.
FROM python:3.12-slim

ARG MODELTRACE_REPOSITORY=https://github.com/xqy2006/ModelTrace.git
ARG MODELTRACE_REF=main

RUN apt-get update \
    && apt-get install --no-install-recommends -y git ca-certificates \
    && rm -rf /var/lib/apt/lists/* \
    && git clone --depth 1 "${MODELTRACE_REPOSITORY}" /opt/modeltrace \
    && cd /opt/modeltrace \
    && if [ "${MODELTRACE_REF}" != "main" ]; then git fetch --depth 1 origin "${MODELTRACE_REF}" && git checkout --detach FETCH_HEAD; fi

WORKDIR /opt/modeltrace
RUN pip install --no-cache-dir -r requirements.txt gunicorn

ENV PYTHONUNBUFFERED=1
EXPOSE 7860

CMD ["gunicorn", "--bind=0.0.0.0:7860", "--workers=1", "--threads=4", "--timeout=900", "app:app"]

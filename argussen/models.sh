# The AI model: a fixed release of ArgusSen/ai-models and the SHA-256 of each file, so a changed upload is never used.
# Used by the Home Assistant app (run.sh) – and by the start script of the standalone server. How the server is run is here too.
# RF-DETR nano rebuilt by ArgusSen (ai-model/make-model.py: the same weights, 8-bit numbers) – opens only in argussen-ai
MODEL=rf-detr-n
MODEL_URL="https://github.com/ArgusSen/ai-models/releases/download/v3"
MODEL_ONNX_SHA256=24bc3a61f6a3082ea784ec7311b8fafe227d9068bf139b130707d70971974e8c
MODEL_YAML_SHA256=17931822374d2a8143d97f5f875d9aa7d339624925669c490586226b8b79bec2

# download_model <file> <url> <sha256>: downloads only if the file is missing or has the wrong checksum. The caller
# defines log_info and log_error.
download_model() {
  local file="$1" url="$2" sum="$3"
  if [ -s "${file}" ] && echo "${sum}  ${file}" | sha256sum -c --status; then
    return 0
  fi
  log_info "Downloading the AI model $(basename "${file}") …"
  if curl -fsSL --retry 3 -o "${file}.tmp" "${url}" && echo "${sum}  ${file}.tmp" | sha256sum -c --status; then
    mv "${file}.tmp" "${file}"
    return 0
  fi
  rm -f "${file}.tmp" "${file}"
  log_error "Could not download $(basename "${file}") (or its checksum did not match)"
  return 1
}

# What the AI needs on an Intel graphics chip (made by ai-model/gpu/make-gpu.sh): OpenVINO, Intel's driver and the model in 16 bit.
# Only downloaded when it is chosen in ArgusSen.
GPU_URL="${ARGUSSEN_GPU_URL:-https://github.com/ArgusSen/ai-models/releases/download/gpu-v1}"
GPU_GEN12_SHA256=e96378da8a823b69478a45d5d462c3b2d94205b87130195b0460c4c5134d4654
GPU_LEGACY_SHA256=a0b79fa62708f9ea3bbf22ab8c793b6fd084b084e5277afb4f3cb3601365aa32

# gpu_kind: which package the machine's graphics chip needs – gen12 (11th generation and newer), legacy (5th to 10th) or nothing.
gpu_kind() {
  local d id
  [ "$(uname -m)" = x86_64 ] || return 0
  for d in /sys/class/drm/renderD*; do
    [ -e "/dev/dri/$(basename "$d")" ] && [ "$(cat "$d/device/vendor" 2>/dev/null)" = 0x8086 ] || continue
    id=$(cat "$d/device/device" 2>/dev/null || true)
    case "${id}" in
      0x04* | 0x0a[0-7]* | 0x0c* | 0x0d* | 0x01* | 0x0f* | 0x2*) ;; # 4th generation and older (and Atoms from then): no driver
      0x16* | 0x19* | 0x59* | 0x87* | 0x3e* | 0x9b* | 0x5a* | 0x1a* | 0x0a8* | 0x31* | 0x8a* | 0x45* | 0x4e*) echo legacy; return 0 ;;
      0x*) echo gen12; return 0 ;;
    esac
  done
}

# prepare_gpu <folder>: downloads and unpacks the package for this machine's chip. Prints why, if that is not possible.
prepare_gpu() {
  local dir="$1" kind sum
  kind=$(gpu_kind)
  [ -n "${kind}" ] || { echo "no Intel graphics chip that can be used was found"; return 1; }
  [ "${kind}" = gen12 ] && sum=${GPU_GEN12_SHA256} || sum=${GPU_LEGACY_SHA256}
  [ "$(cat "${dir}/package" 2>/dev/null)" != "${sum}" ] || return 0
  rm -rf "${dir:?}"
  mkdir -p "${dir}"
  if ! curl -fsSL --retry 3 -o "${dir}/package.tmp" "${GPU_URL}/argussen-gpu-${kind}.tar.gz" ||
    ! echo "${sum}  ${dir}/package.tmp" | sha256sum -c --status; then
    rm -rf "${dir:?}"
    echo "the driver for the graphics chip could not be downloaded"
    return 1
  fi
  if ! tar -xzf "${dir}/package.tmp" -C "${dir}" --no-same-owner; then
    rm -rf "${dir:?}"
    echo "the driver for the graphics chip could not be unpacked (is the disk full?)"
    return 1
  fi
  rm -f "${dir}/package.tmp"
  echo "${sum}" > "${dir}/package"
}

# ai_state: off, processor, preparing (the graphics chip), ready – or why the graphics chip is not used. What is wanted is chosen in ArgusSen
# (Settings → General), which writes off, processor or graphics in the file "ai-run". Uses the variables of run_builtin_ai.
ai_state() {
  case "$(cat "${choice}" 2>/dev/null)" in
    processor) echo processor ;;
    graphics)
      if [ -s "${choice}.why" ]; then cat "${choice}.why"
      elif [ -e "${choice}.ready" ]; then echo ready
      else echo preparing; fi ;;
    *) echo off ;;
  esac
}

# run_builtin_ai <data folder>: runs argussen-ai with its model on 127.0.0.1:32168 when that is chosen in ArgusSen, on the processor or
# the graphics chip, for ever.
run_builtin_ai() {
  local dir="$1/models" choice="$1/ai-run" state pid began run fails=0 preparing=""
  rm -f "${choice}.why" "${choice}.ready"
  mkdir -p "${dir}"
  # models that are no longer used, and the download cache of Blue Onyx, the built-in AI before 1.3.0 (100–250 MB)
  find "${dir}" -maxdepth 1 -type f ! -name "${MODEL}.*" -delete
  rm -rf "${dir}/.cache/huggingface" || true
  while true; do
    state=$(ai_state)
    case "${state}" in
      off | processor) # the graphics chip is not wanted (any more): up to 600 MB
        fails=0
        [ -n "${preparing}" ] && kill -0 "${preparing}" 2>/dev/null || rm -rf "${dir:?}/gpu" "${choice}.why" "${choice}.ready" ;;
    esac
    if [ "${state}" = off ]; then
      sleep 3
      continue
    fi
    if ! download_model "${dir}/${MODEL}.onnx" "${MODEL_URL}/${MODEL}.onnx" "${MODEL_ONNX_SHA256}" ||
      ! download_model "${dir}/${MODEL}.yaml" "${MODEL_URL}/${MODEL}.yaml" "${MODEL_YAML_SHA256}"; then
      sleep 60
      continue
    fi
    if [ "${state}" = preparing ] && ! { [ -n "${preparing}" ] && kill -0 "${preparing}" 2>/dev/null; }; then
      log_info "The AI is to use the graphics chip (the first time, 170–230 MB are downloaded) – until then it uses the processor"
      ( if why=$(prepare_gpu "${dir}/gpu"); then touch "${choice}.ready"; else
          log_error "${why} – the AI uses the processor"
          echo "${why}" > "${choice}.why"
        fi ) &
      preparing=$!
    fi
    # without the environment (Home Assistant's token); argussen-ai gives up its rights once the model is open
    run=(env -i PATH="${PATH}" HOME="${dir}" LD_LIBRARY_PATH="/opt/argus/ai:${dir}/gpu")
    case "${state}" in
      ready) run+=(OCL_ICD_VENDORS="${dir}/gpu/" LD_PRELOAD="${dir}/gpu/libcpus.so" /opt/argus/ai/argussen-ai -gpu "${dir}/gpu") ;;
      processor) run+=(/opt/argus/ai/argussen-ai) ;;
      *) run+=(/opt/argus/ai/argussen-ai -note "${state}") ;;
    esac
    log_info "Starting built-in AI (model ${MODEL})"
    began=${SECONDS}
    "${run[@]}" -model "${dir}/${MODEL}.onnx" > >(sed -u "s/^/AI(${MODEL}): /") 2>&1 &
    pid=$!
    while kill -0 "${pid}" 2>/dev/null && [ "$(ai_state)" = "${state}" ]; do sleep 3; done
    if kill "${pid}" 2>/dev/null; then # it runs: the choice was changed
      wait "${pid}" || true
      continue
    fi
    wait "${pid}" || true
    if [ "${state}" = ready ]; then
      [ $((SECONDS - began)) -lt 600 ] && fails=$((fails + 1)) || fails=1
      if [ "${fails}" -ge 3 ]; then
        rm -rf "${dir:?}/gpu/cache" # made ready again next time
        echo "it stopped working 3 times in a row" > "${choice}.why"
        log_error "The AI stopped 3 times on the graphics chip – it uses the processor until ArgusSen is started again"
      fi
    fi
    log_info "Built-in AI (${MODEL}) stopped – restarting in 10 s"
    sleep 10
  done
}

# run_server <command …>: runs ArgusSen. If it stops by itself (a fault), it is started again after 5 s, later up to 60 s.
# A polite stop (docker stop, Home Assistant stopping the app) is passed on.
run_server() {
  local pid="" code="" wait=5 began stopping=""
  trap 'stopping=1; [ -z "${pid}" ] || kill -TERM "${pid}" 2>/dev/null || true' TERM INT
  while true; do
    began=${SECONDS}
    ARGUSSEN_FAULT="${code}" "$@" &
    pid=$!
    code=0
    wait "${pid}" || code=$?
    while kill -0 "${pid}" 2>/dev/null; do # wait also returns when a signal comes
      code=0
      wait "${pid}" || code=$?
    done
    [ -z "${stopping}" ] || return 0
    [ $((SECONDS - began)) -lt 300 ] || wait=5
    log_error "ArgusSen stopped by itself (code ${code}) – starting it again in ${wait} s"
    sleep "${wait}" &
    pid=$!
    wait "${pid}" || true
    [ -z "${stopping}" ] || return 0
    wait=$((wait < 30 ? wait * 2 : 60))
  done
}

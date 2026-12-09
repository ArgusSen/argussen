# AI models: a fixed revision on Hugging Face and the SHA-256 of each file, so a changed upload is never used.
# Used by the Home Assistant app (run.sh) – and by the start script of the standalone server.
# model → "repository revision model-type onnx-sha256 yaml-sha256"
declare -A MODELS=(
  [rf-detr-n]="xnorpx/rf-detr 5deb550b9ebc2d24c0a1872a2af50692936eef4e rf-detr cdb8176a6169fa93c1896827e4e416c2190ed042649433b81d1fb5cc2a35ba96 17931822374d2a8143d97f5f875d9aa7d339624925669c490586226b8b79bec2"
  [rt-detrv2-s]="xnorpx/rt-detr2-onnx c7d9ed2f629cc8279ea0f6b84e1a86f7b82f0795 rt-detrv2 c849b46a43925d0c24d88c7cab096fc8158ade265b7be1ae433e3effe5758a6a ed029ee87019fa769269fcff15eda24a15c17dcea42b70f4dd0e3ab744503e7d"
  [rf-detr-s]="xnorpx/rf-detr 5deb550b9ebc2d24c0a1872a2af50692936eef4e rf-detr 1c695bf4060952f68a39e5f1e4d613f00d1acda20818144287d4c2cb920239a4 17931822374d2a8143d97f5f875d9aa7d339624925669c490586226b8b79bec2"
  [rf-detr-m]="xnorpx/rf-detr 5deb550b9ebc2d24c0a1872a2af50692936eef4e rf-detr 53c8e6e9960784e34d42cb71cdd19014585a52012b293d8d4db6dde73c333eda 17931822374d2a8143d97f5f875d9aa7d339624925669c490586226b8b79bec2"
  [rt-detrv2-m]="xnorpx/rt-detr2-onnx c7d9ed2f629cc8279ea0f6b84e1a86f7b82f0795 rt-detrv2 a3a7bc94da99678f788f35aeb6078e1045f4f038b266316e769c09fb51abc62d ed029ee87019fa769269fcff15eda24a15c17dcea42b70f4dd0e3ab744503e7d"
  # ArgusSen's own package model (RF-DETR nano trained on public CC BY 4.0 data, one class "package"; round 3 2026-12-01: also packages seen from above).
  # NOT on Hugging Face yet: until it is, the two files must be placed in the models folder by hand (the checksums
  # are still checked).
  [package]="ArgusSen/package-model unpublished rf-detr 4f44fdb81c1d69d594cfa2b571d25038f9435158a923dd71c3899a977d817c8d 45f5719131aaab95a682440506e6c94bcd0b0f8247ae03cb86b6f5adc1ff7279"
)
# Blue Onyx's own name for each model type (in its config file)
declare -A BLUE_ONYX_TYPE=([rf-detr]=RfDetr [rt-detrv2]=RtDetrv2)

# ArgusSen's own copy of the models (github.com/ArgusSen/ai-models, release v1) – used only if the original download
# fails; the checksum is the same, so it is byte for byte the same file.
MODELS_MIRROR="https://github.com/ArgusSen/ai-models/releases/download/v1"

# download_model <file> <url> <sha256> [fallback url]: downloads only if the file is missing or has the wrong checksum;
# tries the fallback (ArgusSen's mirror) when the first address fails. The caller defines log_info and log_error.
download_model() {
  local file="$1" url="$2" sum="$3" fallback="${4:-}" u
  if [ -s "${file}" ] && echo "${sum}  ${file}" | sha256sum -c --status; then
    return 0
  fi
  log_info "Downloading the AI model $(basename "${file}") …"
  for u in "${url}" ${fallback:+"${fallback}"}; do
    if curl -fsSL --retry 3 -o "${file}.tmp" "${u}" && echo "${sum}  ${file}.tmp" | sha256sum -c --status; then
      mv "${file}.tmp" "${file}"
      [ "${u}" = "${url}" ] || log_info "$(basename "${file}") came from ArgusSen's own copy (the original was not available)"
      return 0
    fi
    rm -f "${file}.tmp"
  done
  rm -f "${file}"
  log_error "Could not download $(basename "${file}") (or its checksum did not match)"
  return 1
}

# start_builtin_ai <model> <models-dir> [port] [other models to keep, space separated]: downloads the model (if needed) and runs Blue Onyx
# on 127.0.0.1:<port> (default 32168), restarted if it stops. Returns 1 if the model could not be downloaded.
# A second model (e.g. one for the night) runs as its own process on another port; each process gets its own config file,
# because Blue Onyx otherwise keeps settings in a shared file next to its program and mixes them up (e.g. the model type).
start_builtin_ai() {
  local model="$1" dir="$2" port="${3:-32168}" keep="${4:-}" repo rev type sum_onnx sum_yaml ok=1
  read -r repo rev type sum_onnx sum_yaml <<< "${MODELS[${model}]:-}"
  if [ -z "${repo}" ]; then
    log_error "Unknown AI model '${model}' (${!MODELS[*]})"
    return 1
  fi
  mkdir -p "${dir}"
  local base="https://huggingface.co/${repo}/resolve/${rev}"
  local mirror="${MODELS_MIRROR}"
  [ "${repo}" != "${repo#xnorpx/}" ] || mirror="" # only the upstream models are mirrored
  download_model "${dir}/${model}.onnx" "${base}/${model}.onnx" "${sum_onnx}" ${mirror:+"${mirror}/${model}.onnx"} || ok=0
  download_model "${dir}/${model}.yaml" "${base}/${model}.yaml" "${sum_yaml}" ${mirror:+"${mirror}/${model}.yaml"} || ok=0
  # models that are no longer used are removed (they can be downloaded again)
  local not=(! -name "${model}.*") k
  for k in ${keep}; do not+=(! -name "${k}.*"); done
  find "${dir}" -maxdepth 1 -type f "${not[@]}" ! -name "blue_onyx_*.json" -delete
  [ "${ok}" = 1 ] || return 1
  # Blue Onyx only uses the model's file name and looks for it next to its own program – otherwise it downloads its own
  # copy from Hugging Face (without our fixed revision and checksum) and copies it in at every start. Links to the
  # checked files make it use exactly those. If a link cannot be made, Blue Onyx still works as before.
  local ai=/opt/argus/ai f
  find "${ai}" -maxdepth 1 \( -name '*.onnx' -o -name '*.yaml' \) "${not[@]}" -delete || true
  for f in "${model}.onnx" "${model}.yaml"; do
    ln -sfn "${dir}/${f}" "${ai}/${f}" || log_error "Could not link ${f} for the AI – it downloads its own copy"
  done
  rm -rf "${dir}/.cache/huggingface" || true # Blue Onyx's own download cache from before (100–250 MB)
  local cfg="${dir}/blue_onyx_${port}.json"
  jq -n --argjson port "${port}" --arg model "${dir}/${model}.onnx" --arg type "${BLUE_ONYX_TYPE[${type}]}" \
    '{port:$port, request_timeout:15, worker_queue_size:null, model:$model, object_detection_model_type:$type,
      object_classes:null, object_filter:[], log_level:"Warn", log_path:null, confidence_threshold:0.5, force_cpu:false,
      intra_threads:2, inter_threads:2, save_image_path:null, save_ref_image:false, gpu_index:0, save_stats_path:null}' > "${cfg}"
  rm -f /opt/argus/ai/blue_onyx_config.json  # never the shared file
  log_info "Starting built-in AI (Blue Onyx, model ${model}, port ${port})"
  (
    cd /opt/argus/ai
    while true; do
      HOME="${dir}" LD_LIBRARY_PATH=/opt/argus/ai ORT_DYLIB_PATH=/opt/argus/ai/libonnxruntime.so \
        ./blue_onyx --config "${cfg}" --port "${port}" --model "${dir}/${model}.onnx" --object-detection-model-type "${type}" \
        --log-level warn 2>&1 | sed -u "s/^/AI(${model}): /"
      log_info "Built-in AI (${model}) stopped – restarting in 10 s"
      sleep 10
    done
  ) &
}

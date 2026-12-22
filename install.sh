#!/usr/bin/env bash
set -euo pipefail

usage() { echo 'Usage: install.sh [--system | --prefix DIR] [--version X.Y.Z]'; }
fail()
{
  echo "agenux: $*" >&2
  exit 1
}
prefix="${HOME:-}/.local"
version=
system=0
custom=0
while (($#))
do
  case "$1" in
    -h | --help)
      usage
      exit 0
      ;;
    --system)
      system=1
      shift
      ;;
    --prefix | --version)
      [[ $# -ge 2 && -n $2 ]] || fail "missing value for $1"
      if [[ $1 == --prefix ]]
      then
        custom=1
        prefix=$2
      else
        version=${2#v}
      fi
      shift 2
      ;;
    *) fail "unknown option: $1" ;;
  esac
done

if [[ ${system} == 0 && ${custom} == 0 && -z ${HOME:-} ]]; then fail 'set HOME or choose --prefix'; fi
if [[ ${system} == 1 ]]
then
  [[ ${custom} == 0 && ${EUID} == 0 ]] || fail 'use sudo bash install.sh --system without --prefix'
  prefix=/usr/local
  umask 022
  [[ -d /run/systemd/system && -x /usr/bin/python3 ]] || fail 'system mode requires systemd and Python 3'
fi
if [[ ${prefix%/} == /usr/local && -e /var/lib/agenux-deployment ]]
then
  fail 'managed system detected; run agenux upgrade'
fi

platform=$(uname -s)
[[ ${platform} == Linux ]] || fail 'this installer requires Linux'
case "$(uname -m)" in
  x86_64) arch=amd64 ;;
  aarch64 | arm64) arch=arm64 ;;
  *) fail 'supported architectures: amd64 and arm64' ;;
esac
repo=https://github.com/leo1394/agenux
fetch() { curl -fsSL --proto '=https' --proto-redir '=https' --connect-timeout 15 --max-time 180 "$@"; }
latest=0
if [[ -z ${version} ]]
then
  latest=1
  url=$(
    set -e
    fetch -o /dev/null -w '%{url_effective}' "${repo}/releases/latest"
  )
  version=${url##*/}
  version=${version#agenux-}
  version=${version#v}
fi
[[ ${version} =~ ^[0-9]+\.[0-9]+\.[0-9]+$ ]] || fail 'expected a stable X.Y.Z release'
if [[ ${latest} == 1 && -L "${prefix}/lib/agenux/current" ]]
then
  target=$(readlink "${prefix}/lib/agenux/current")
  active=${target##*/}
  installed=${active%-*}
  newest=$(printf '%s\n' "${installed}" "${version}" | sort -V | tail -1)
  [[ ${newest} == "${version}" ]] || fail "installed version ${installed} is newer than ${version}"
fi
asset="agenux_${version}_linux_${arch}.tar.gz"
base="${repo}/releases/download/v${version}"
work=$(mktemp -d)
stage=
cleanup()
{
  rm -rf -- "${work}"
  if [[ -n ${stage} ]]; then rm -rf -- "${stage}"; fi
}
trap cleanup EXIT
fetch "${base}/${asset}" -o "${work}/${asset}"
fetch "${base}/SHA256SUMS" -o "${work}/SHA256SUMS"
digest=$(awk -v name="${asset}" '$2 == name { print $1 }' "${work}/SHA256SUMS")
[[ ${digest} =~ ^[0-9a-f]{64}$ ]] || fail 'missing or invalid release checksum'
(cd "${work}" && printf '%s  %s\n' "${digest}" "${asset}" | sha256sum -c -)

mkdir -p "${prefix}"
prefix=$(cd "${prefix}" && pwd -P)
root="${prefix}/lib/agenux"
mkdir -p "${root}" "${prefix}/bin"
stage=$(mktemp -d "${root}/.install.XXXXXXXX")
programs=(agenux agenux-exec agenux-install agenux-state-check)
files=(libexec/agenux/bridge.ts libexec/agenux/requirements.txt LICENSE NOTICE)
for name in "${programs[@]}"; do files+=("bin/${name}"); done
for file in "${files[@]}"
do
  mkdir -p "${stage}/$(dirname "${file}")"
  tar -xzOf "${work}/${asset}" "${file}" >"${stage}/${file}"
  [[ -s "${stage}/${file}" ]] || fail "empty release file: ${file}"
done
chmod 755 "${stage}" "${stage}"/bin/*
if [[ ${system} == 1 ]]
then
  "${stage}/bin/agenux" help init >/dev/null || fail 'release does not support system provisioning'
fi
release="${root}/${version}-${digest}"
if [[ ! -d ${release} ]]
then
  mv -T "${stage}" "${release}"
  stage=
fi
install -m 0644 "${BASH_SOURCE[0]}" "${release}/.install.sh.$$"
mv -f "${release}/.install.sh.$$" "${release}/install.sh"
for name in "${programs[@]}"
do
  dest="${prefix}/bin/${name}"
  if [[ -e ${dest} || -L ${dest} ]]
  then
    target=$(readlink "${dest}" || true)
    [[ -L ${dest} && ${target} == "${root}/current/bin/${name}" ]] || fail "existing installation at ${dest}; choose another --prefix"
  fi
done
for name in "${programs[@]}"
do
  dest="${prefix}/bin/${name}"
  if [[ ! -L ${dest} ]]; then ln -s "${root}/current/bin/${name}" "${dest}"; fi
done
switch=$(mktemp -d "${root}/.switch.XXXXXXXX")
ln -s "${release}" "${switch}/current"
mv -Tf "${switch}/current" "${root}/current"
rmdir "${switch}"
printf 'Installed Agenux %s in %s/bin\n' "${version}" "${prefix}"
if [[ ${system} == 1 ]]; then "${prefix}/bin/agenux" init; fi

#!/usr/bin/env bash
set -euo pipefail

GPU_VIDEO=0000:01:00.0
GPU_AUDIO=0000:01:00.1
VFIO_CONF=/etc/modprobe.d/pi-stt-vfio.conf
INITRAMFS_MODULES=/etc/initramfs-tools/modules

if [[ $EUID -ne 0 ]]; then
  exec sudo "$0" "$@"
fi

operator=${SUDO_USER:-avirus}

if sudo -u "$operator" virsh domstate pi-stt 2>/dev/null | grep -qx running; then
  printf 'pi-stt is still running; shut it down first: virsh shutdown pi-stt\n' >&2
  exit 1
fi

driver_of() {
  basename "$(readlink -f "/sys/bus/pci/devices/$1/driver" 2>/dev/null)" 2>/dev/null || printf 'none\n'
}

changed=0

if [[ -f $VFIO_CONF ]]; then
  rm -f "$VFIO_CONF"
  printf 'removed %s\n' "$VFIO_CONF"
  changed=1
fi

if grep -qxE 'vfio|vfio_iommu_type1|vfio_pci' "$INITRAMFS_MODULES" 2>/dev/null; then
  sed -i '/^vfio$/d;/^vfio_iommu_type1$/d;/^vfio_pci$/d' "$INITRAMFS_MODULES"
  printf 'removed vfio module lines from %s\n' "$INITRAMFS_MODULES"
  changed=1
fi

if ((changed)); then
  update-initramfs -u
else
  printf 'vfio boot plumbing already absent; initramfs unchanged\n'
fi

for device in "$GPU_VIDEO" "$GPU_AUDIO"; do
  if [[ $(driver_of "$device") == vfio-pci ]]; then
    printf '%s\n' "$device" > /sys/bus/pci/drivers/vfio-pci/unbind
    printf 'unbound %s from vfio-pci\n' "$device"
  fi
done

for module in vfio_pci vfio_iommu_type1 vfio; do
  if lsmod | awk '{print $1}' | grep -qx "$module"; then
    rmmod "$module" 2>/dev/null || true
  fi
done

if [[ $(driver_of "$GPU_VIDEO") != nvidia ]]; then
  modprobe nvidia
  modprobe nvidia_uvm 2>/dev/null || true
  modprobe nvidia_drm 2>/dev/null || true
fi

if [[ $(driver_of "$GPU_AUDIO") != snd_hda_intel ]]; then
  modprobe snd_hda_intel 2>/dev/null || true
  if [[ ! -e /sys/bus/pci/devices/$GPU_AUDIO/driver && -d /sys/bus/pci/drivers/snd_hda_intel ]]; then
    printf '%s\n' "$GPU_AUDIO" > /sys/bus/pci/drivers/snd_hda_intel/bind 2>/dev/null || true
  fi
fi

printf '%s driver=%s\n' "$GPU_VIDEO" "$(driver_of "$GPU_VIDEO")"
printf '%s driver=%s\n' "$GPU_AUDIO" "$(driver_of "$GPU_AUDIO")"

if [[ $(driver_of "$GPU_VIDEO") != nvidia ]]; then
  printf 'GPU did not bind to nvidia; a reboot may be required.\n' >&2
  exit 1
fi

for _ in $(seq 1 10); do
  if sudo -u "$operator" nvidia-smi >/dev/null 2>&1; then
    break
  fi
  sleep 3
done
sudo -u "$operator" nvidia-smi
printf '\nGPU is back on the host NVIDIA driver. Reboot is not required for this\n'
printf 'session; the initramfs/modprobe.d changes govern the next boot.\n'

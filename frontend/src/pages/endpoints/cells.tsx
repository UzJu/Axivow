import {
  AppleFilled,
  DesktopOutlined,
  LinuxOutlined,
  WindowsFilled,
} from '@ant-design/icons';
import { useIntl } from '@umijs/max';
import type { ReactNode } from 'react';
import { osNames, statusLabels } from './model';

const osIcons: Record<string, ReactNode> = {
  darwin: <AppleFilled />,
  windows: <WindowsFilled />,
  linux: <LinuxOutlined />,
};

/** Platform identity: vendor icon, readable OS name, and the arch it runs. */
export function OSBadge({
  os,
  architecture,
}: {
  os: string;
  architecture?: string;
}) {
  return (
    <span className="endpoint-os">
      <span className="endpoint-os-icon" aria-hidden>
        {osIcons[os] ?? <DesktopOutlined />}
      </span>
      <span>{osNames[os] ?? os}</span>
      {architecture ? (
        <span className="endpoint-arch">{architecture}</span>
      ) : null}
    </span>
  );
}

/** Filled dot + localised label; the dot carries the state colour. */
export function StatusBadge({ status }: { status: string }) {
  const intl = useIntl();
  const descriptor = statusLabels[status];
  return (
    <span className={`endpoint-status is-${status}`}>
      <i aria-hidden />
      {descriptor ? intl.formatMessage(descriptor) : status}
    </span>
  );
}

import { QuestionCircleOutlined } from '@ant-design/icons';
import { Tooltip } from 'antd';
import type { ReactNode } from 'react';

type Props = {
  title: ReactNode;
  label: string;
};

/** 说明性文案的悬停入口：antd Tooltip + 问号图标。 */
export default function HelpTip({ title, label }: Props) {
  return (
    <Tooltip title={title}>
      <QuestionCircleOutlined aria-label={label} tabIndex={0} />
    </Tooltip>
  );
}

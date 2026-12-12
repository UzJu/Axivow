import { QuestionCircleOutlined } from '@ant-design/icons';
import { Space, Tooltip } from 'antd';

export default function FilterLabel({
  text,
  tooltip,
}: {
  text: string;
  tooltip?: string;
}) {
  return (
    <Space size={4}>
      {text}
      {tooltip ? (
        <Tooltip title={tooltip}>
          <QuestionCircleOutlined />
        </Tooltip>
      ) : null}
    </Space>
  );
}

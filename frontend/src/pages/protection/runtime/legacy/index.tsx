import { useModel, Link } from '@umijs/max';
import { Button, Space } from 'antd';
import { ArrowLeftOutlined } from '@ant-design/icons';
import { JudgmentSettingsWorkspace } from '../JudgmentSettingsWorkspace';

/**
 * 旧配置入口：完整研判工作区，含同步研判参数、正文来源与检测计划，
 * 仅作为回滚入口保留（不提供页面链接）；新运行时检测页提供异步检测、
 * 告警发布与自动拦截三个开关。
 */
export default function LegacyRuntimeSettingsPage() {
  const { initialState } = useModel('@@initialState');
  const permissions = initialState?.currentUser?.permissions ?? [];
  const canEdit = permissions.includes('policies:draft');

  return (
    <>
      <Space style={{ marginBottom: 12 }}>
        <Link to="/protection/runtime">
          <Button icon={<ArrowLeftOutlined />}>返回运行时检测</Button>
        </Link>
      </Space>
      <JudgmentSettingsWorkspace canEdit={canEdit} />
    </>
  );
}

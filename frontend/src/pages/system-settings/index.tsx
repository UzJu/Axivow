import { SettingOutlined } from '@ant-design/icons';
import { useIntl } from '@umijs/max';
import { Tabs } from 'antd';
import { PageHeading } from '@/components/SecurityPage';
import AiModelsTab from './ai-models';
import AssessmentSettings from './assessment-settings';
import { useSettingsStyles } from './styles';

export default function SystemSettingsPage() {
  const intl = useIntl();
  const { styles } = useSettingsStyles();
  return (
    <div className={styles.page}>
      <PageHeading
        icon={<SettingOutlined />}
        title={intl.formatMessage({
          id: 'pages.settings.title',
          defaultMessage: '系统配置',
        })}
        subtitle={intl.formatMessage({
          id: 'pages.settings.subtitle',
          defaultMessage: '管理全局系统能力与服务连接。',
        })}
      />
      <Tabs
        defaultActiveKey="models"
        items={[
          {
            key: 'models',
            label: intl.formatMessage({
              id: 'pages.settings.tabModels',
              defaultMessage: 'AI 模型',
            }),
            children: <AiModelsTab />,
          },
          {
            key: 'assessment',
            label: intl.formatMessage({
              id: 'pages.settings.tabAssessment',
              defaultMessage: '技能评估',
            }),
            children: <AssessmentSettings />,
          },
        ]}
      />
    </div>
  );
}

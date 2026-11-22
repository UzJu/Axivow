import { App, Alert, Form, Input, Modal, Radio } from 'antd';
import { useState } from 'react';
import type { SkillTask } from '@/services/axivow/assessments';
import { disposeSkill } from '@/services/axivow/assessments';
import { shortPath } from './presentation';
import styles from './style.module.less';

const { TextArea } = Input;

export default function DispositionModal({
  open,
  task,
  onClose,
  onDone,
}: {
  open: boolean;
  task: SkillTask;
  onClose: () => void;
  onDone?: () => void;
}) {
  const { message } = App.useApp();
  const [form] = Form.useForm<{ action: 'quarantine' | 'delete'; reason: string }>();
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState('');
  const action = Form.useWatch('action', form) ?? 'quarantine';
  const destructive = action === 'delete';

  const submit = async () => {
    let values: { action: 'quarantine' | 'delete'; reason: string };
    try {
      values = await form.validateFields();
    } catch {
      return;
    }
    setBusy(true);
    setError('');
    try {
      const result = await disposeSkill({
        asset_id: task.asset_id,
        asset_version_id: task.asset_version_id,
        endpoint_id: task.endpoint_id,
        action: values.action,
        source_path: task.source_path,
        content_hash: task.content_hash,
        reason: values.reason.trim(),
      });
      message.success(
        `处置请求已提交（${result.id.slice(0, 8)}），等待终端确认执行结果`,
      );
      onDone?.();
      onClose();
    } catch (err) {
      setError(
        err instanceof Error ? err.message : '处置请求提交失败，请重试',
      );
    } finally {
      setBusy(false);
    }
  };

  return (
    <Modal
      open={open}
      title="处置 Skill"
      onCancel={() => !busy && onClose()}
      onOk={submit}
      okText={destructive ? '确认删除' : '确认隔离'}
      okButtonProps={{ danger: destructive, loading: busy }}
      cancelText="取消"
      width={560}
      destroyOnHidden
    >
      {error && (
        <Alert type="error" showIcon title={error} style={{ marginBottom: 16 }} />
      )}
      <p className={styles.dispositionLead}>
        处置请求会下发到 <strong>{task.endpoint_hostname || '未知终端'}</strong>
        ，由端点 Agent 重新校验 Skill 路径与内容哈希后执行；提交成功不等于已在终端生效。
      </p>
      <dl className={styles.dispositionInfo}>
        <div>
          <dt>终端</dt>
          <dd>
            {task.endpoint_hostname || '未知终端'}
            {task.endpoint_os ? ` · ${task.endpoint_os}` : ''}
          </dd>
        </div>
        <div>
          <dt>Skill 路径</dt>
          <dd>
            <code title={task.source_path}>{shortPath(task.source_path)}</code>
          </dd>
        </div>
        <div>
          <dt>内容版本</dt>
          <dd>
            <code title={task.content_hash}>{task.content_hash.slice(0, 12)}</code>
          </dd>
        </div>
        <div>
          <dt>覆盖终端</dt>
          <dd>
            {task.observation_count > 1
              ? `共 ${task.observation_count} 台，本次只处置当前终端`
              : '1 台'}
          </dd>
        </div>
      </dl>
      <Form
        form={form}
        layout="vertical"
        initialValues={{ action: 'quarantine' }}
      >
        <Form.Item name="action" label="处置方式">
          <Radio.Group
            options={[
              {
                value: 'quarantine',
                label: '隔离（重命名 SKILL.md，可恢复）',
              },
              { value: 'delete', label: '删除（不可逆，保留归档）' },
            ]}
          />
        </Form.Item>
        <Form.Item
          name="reason"
          label="处置原因"
          rules={[
            { required: true, message: '请填写处置原因' },
            { min: 4, message: '至少填写 4 个字符' },
          ]}
        >
          <TextArea
            rows={3}
            maxLength={500}
            showCount
            placeholder="例如：检测到提示词注入与凭据访问，需先隔离再复核"
          />
        </Form.Item>
      </Form>
      {task.observation_count > 1 && (
        <Alert
          type="warning"
          showIcon
          title="其他终端上的同版本 Skill 不会自动处置"
          description={`该版本在 ${task.observation_count} 台终端被观察到。需要逐台确认路径后分别处置。`}
        />
      )}
    </Modal>
  );
}

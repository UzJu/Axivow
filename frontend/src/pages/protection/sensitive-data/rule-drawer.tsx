import { useIntl } from '@umijs/max';
import {
  Alert,
  Button,
  Drawer,
  Form,
  Input,
  InputNumber,
  Select,
  Space,
  Tag,
  Typography,
} from 'antd';
import { useEffect, useMemo } from 'react';
import HelpTip from '@/components/HelpTip';
import type {
  SensitiveDetector,
  SensitiveRule,
} from '@/services/axivow/sensitive-protection';
import {
  blockIssueOf,
  EVENT_SPECS,
  fieldOptionsFor,
  isRedactableEvent,
  isSyncEvent,
} from './catalog';

type Props = {
  open: boolean;
  initial: SensitiveRule | null;
  detectors: SensitiveDetector[];
  existing: SensitiveRule[];
  draftMode: 'observe' | 'block';
  canDraft: boolean;
  onClose: () => void;
  onSubmit: (rule: SensitiveRule) => void;
};

type FormValues = {
  id: string;
  priority: number;
  event: string;
  field?: string[];
  detector: string;
  action: SensitiveRule['action'];
  replacement?: string;
};

function defaultRuleId(existing: SensitiveRule[]): string {
  let index = existing.length + 1;
  while (existing.some((rule) => rule.id === `rule-${index}`)) {
    index += 1;
  }
  return `rule-${index}`;
}

/**
 * 运行规则抽屉：事件/字段与识别分类联动，并明确当前事件在 Block 下是否
 * 具备同步执行条件。规则本身由 AI Gateway 执行；端点只做分类检测。
 */
export default function RuleDrawer({
  open,
  initial,
  detectors,
  existing,
  draftMode,
  canDraft,
  onClose,
  onSubmit,
}: Props) {
  const intl = useIntl();
  const [form] = Form.useForm<FormValues>();
  const event = Form.useWatch('event', form);
  const action = Form.useWatch('action', form);
  const fieldValue = Form.useWatch('field', form);
  const editing = Boolean(initial);

  const eventOptions = useMemo(() => {
    const options = EVENT_SPECS.map((spec) => ({
      value: spec.value,
      label: spec.sync
        ? intl.formatMessage(
            {
              id: 'pages.protection.sensitiveData.rule.eventSyncOption',
              defaultMessage: '{event} · 同步控制点',
            },
            { event: spec.value },
          )
        : spec.value,
    }));
    if (initial && !EVENT_SPECS.some((spec) => spec.value === initial.event)) {
      options.push({
        value: initial.event,
        label: intl.formatMessage(
          {
            id: 'pages.protection.sensitiveData.rule.eventOutOfCatalog',
            defaultMessage: '{event} · 目录外事件',
          },
          { event: initial.event },
        ),
      });
    }
    return options;
  }, [initial, intl]);

  const fieldOptions = useMemo(() => {
    const options = fieldOptionsFor(event ?? '').map((value) => ({
      value,
      label: value,
    }));
    if (
      initial?.field &&
      !options.some((option) => option.value === initial.field)
    ) {
      options.push({ value: initial.field, label: initial.field });
    }
    return options;
  }, [event, initial]);

  const sync = isSyncEvent(event ?? '');
  const redactable = isRedactableEvent(event ?? '');
  const effectiveMode = initial?.mode || draftMode;

  useEffect(() => {
    if (!open) return;
    if (initial) {
      form.setFieldsValue({
        id: initial.id,
        priority: initial.priority,
        event: initial.event,
        field: initial.field ? [initial.field] : [],
        detector: initial.detector,
        action: initial.action,
        replacement: initial.replacement ?? '',
      });
      return;
    }
    form.setFieldsValue({
      id: defaultRuleId(existing),
      priority: 100,
      event: 'UserPromptSubmit',
      field: ['prompt'],
      detector: detectors.find((detector) => detector.enabled)?.category ?? '',
      action: 'deny',
      replacement: '',
    });
  }, [open, initial, existing, detectors, form]);

  useEffect(() => {
    if (!open || effectiveMode !== 'block') return;
    if (action === 'deny' && event && !isSyncEvent(event)) {
      form.setFieldValue('action', undefined);
    }
    if (action === 'redact' && event && !isRedactableEvent(event)) {
      form.setFieldValue('action', undefined);
    }
  }, [action, event, effectiveMode, open, form]);

  const incompatibleReason =
    event && action
      ? blockIssueOf(
          {
            mode: initial?.mode,
            action,
            event,
            field: Array.isArray(fieldValue) ? (fieldValue[0] ?? '') : '',
          },
          draftMode,
        )
      : null;
  const incompatible = Boolean(incompatibleReason);

  const submit = async () => {
    const values = await form.validateFields();
    const fieldValue = values.field;
    const field = (
      Array.isArray(fieldValue) ? (fieldValue[0] ?? '') : ''
    ).trim();
    if (
      values.action === 'redact' &&
      field &&
      !field.startsWith('tool_input')
    ) {
      form.setFields([
        {
          name: 'field',
          errors: [
            intl.formatMessage({
              id: 'pages.protection.sensitiveData.rule.redactFieldError',
              defaultMessage: '改写只支持 tool_input 及其子字段',
            }),
          ],
        },
      ]);
      return;
    }
    onSubmit({
      id: values.id.trim(),
      priority: values.priority ?? 0,
      event: values.event,
      field,
      detector: values.detector,
      action: values.action,
      replacement:
        values.action === 'redact'
          ? (values.replacement ?? '').trim() || '[已脱敏]'
          : '',
      ...(initial?.mode ? { mode: initial.mode } : {}),
    });
  };

  return (
    <Drawer
      open={open}
      title={
        editing
          ? intl.formatMessage(
              {
                id: 'pages.protection.sensitiveData.rule.editTitle',
                defaultMessage: '编辑运行规则 · {id}',
              },
              { id: initial?.id },
            )
          : intl.formatMessage({
              id: 'pages.protection.sensitiveData.rule.createTitle',
              defaultMessage: '新建运行规则',
            })
      }
      size={620}
      destroyOnHidden
      onClose={onClose}
      footer={
        canDraft ? (
          <Space>
            <Button onClick={onClose}>
              {intl.formatMessage({
                id: 'pages.protection.sensitiveData.cancel',
                defaultMessage: '取消',
              })}
            </Button>
            <Button type="primary" disabled={incompatible} onClick={submit}>
              {intl.formatMessage({
                id: 'pages.protection.sensitiveData.rule.saveToDraft',
                defaultMessage: '保存到草稿',
              })}
            </Button>
          </Space>
        ) : null
      }
    >
      <Space size={8} style={{ marginBottom: 16 }} wrap>
        <Tag color={effectiveMode === 'block' ? 'red' : 'blue'}>
          {initial?.mode
            ? intl.formatMessage(
                effectiveMode === 'block'
                  ? {
                      id: 'pages.protection.sensitiveData.rules.ruleLevelBlock',
                      defaultMessage: '规则级拦截',
                    }
                  : {
                      id: 'pages.protection.sensitiveData.rules.ruleLevelObserve',
                      defaultMessage: '规则级观察',
                    },
              )
            : intl.formatMessage(
                {
                  id: 'pages.protection.sensitiveData.rule.inheritMode',
                  defaultMessage: '继承发布模式：{mode}',
                },
                {
                  mode: intl.formatMessage(
                    effectiveMode === 'block'
                      ? {
                          id: 'pages.protection.sensitiveData.mode.block',
                          defaultMessage: '拦截',
                        }
                      : {
                          id: 'pages.protection.sensitiveData.mode.observe',
                          defaultMessage: '观察',
                        },
                  ),
                },
              )}
        </Tag>
        <HelpTip
          title={intl.formatMessage({
            id: 'pages.protection.sensitiveData.rule.endpointOnly',
            defaultMessage: '端点只按识别分类检测并脱敏上报，不执行运行规则。',
          })}
          label={intl.formatMessage({
            id: 'pages.protection.sensitiveData.rule.endpointHelpLabel',
            defaultMessage: '端点执行方式',
          })}
        />
      </Space>
      <Form form={form} layout="vertical" disabled={!canDraft}>
        <Form.Item
          name="id"
          label={intl.formatMessage({
            id: 'pages.protection.sensitiveData.rules.name',
            defaultMessage: '规则名称',
          })}
          extra={intl.formatMessage({
            id: 'pages.protection.sensitiveData.rule.idExtra',
            defaultMessage: '同时作为规则唯一 ID；创建后不可修改。',
          })}
          rules={[
            {
              required: true,
              message: intl.formatMessage({
                id: 'pages.protection.sensitiveData.rule.idRequired',
                defaultMessage: '请输入规则名称',
              }),
            },
            {
              validator: async (_, value: string) => {
                const id = value?.trim();
                if (!id) return;
                if (
                  existing.some(
                    (rule) => rule.id === id && rule.id !== initial?.id,
                  )
                ) {
                  throw new Error(
                    intl.formatMessage({
                      id: 'pages.protection.sensitiveData.rule.idExists',
                      defaultMessage: '规则名称已存在',
                    }),
                  );
                }
              },
            },
          ]}
        >
          <Input placeholder="prompt-secrets" disabled={editing} />
        </Form.Item>

        <Space size="large" style={{ display: 'flex' }} align="start">
          <Form.Item
            name="priority"
            label={intl.formatMessage({
              id: 'pages.protection.sensitiveData.rules.priority',
              defaultMessage: '优先级',
            })}
            style={{ width: 120 }}
            extra={intl.formatMessage({
              id: 'pages.protection.sensitiveData.rule.priorityExtra',
              defaultMessage:
                '用于列表排序与治理；Gateway 对同一字段按动作强度执行。',
            })}
          >
            <InputNumber min={0} precision={0} style={{ width: '100%' }} />
          </Form.Item>
          <Form.Item
            name="event"
            label={intl.formatMessage({
              id: 'pages.protection.sensitiveData.rule.event',
              defaultMessage: '事件',
            })}
            style={{ flex: 1 }}
            rules={[
              {
                required: true,
                message: intl.formatMessage({
                  id: 'pages.protection.sensitiveData.rule.eventRequired',
                  defaultMessage: '请选择事件',
                }),
              },
            ]}
            extra={
              event ? (
                <Space size={4} wrap style={{ marginTop: 4 }}>
                  <Tag color={sync ? 'blue' : 'default'}>
                    {intl.formatMessage(
                      sync
                        ? {
                            id: 'pages.protection.sensitiveData.rules.syncPoint',
                            defaultMessage: '同步控制点',
                          }
                        : {
                            id: 'pages.protection.sensitiveData.rules.observeOnly',
                            defaultMessage: '仅观察',
                          },
                    )}
                  </Tag>
                  {redactable ? (
                    <Tag color="orange">
                      {intl.formatMessage({
                        id: 'pages.protection.sensitiveData.rule.redactable',
                        defaultMessage: '可改写 tool_input',
                      })}
                    </Tag>
                  ) : null}
                </Space>
              ) : null
            }
          >
            <Select options={eventOptions} showSearch />
          </Form.Item>
        </Space>

        <Form.Item
          name="field"
          label={intl.formatMessage({
            id: 'pages.protection.sensitiveData.rule.field',
            defaultMessage: '字段',
          })}
          extra={intl.formatMessage({
            id: 'pages.protection.sensitiveData.rule.fieldExtra',
            defaultMessage:
              '可留空表示任意可见字段；改写必须使用 tool_input 前缀。',
          })}
        >
          <Select
            mode="tags"
            maxCount={1}
            options={fieldOptions}
            placeholder="tool_input"
          />
        </Form.Item>

        <Form.Item
          name="detector"
          label={intl.formatMessage({
            id: 'pages.protection.sensitiveData.rules.detector',
            defaultMessage: '识别分类',
          })}
          rules={[
            {
              required: true,
              message: intl.formatMessage({
                id: 'pages.protection.sensitiveData.rule.detectorRequired',
                defaultMessage: '请选择识别分类',
              }),
            },
          ]}
        >
          <Select
            showSearch={{ optionFilterProp: 'label' }}
            options={detectors
              .filter((detector) => detector.enabled)
              .map((detector) => ({
                value: detector.category,
                label: `${detector.name}（${detector.category}）`,
              }))}
          />
        </Form.Item>

        <Form.Item
          name="action"
          label={intl.formatMessage({
            id: 'pages.protection.sensitiveData.rule.hitAction',
            defaultMessage: '命中动作',
          })}
          rules={[
            {
              required: true,
              message: intl.formatMessage({
                id: 'pages.protection.sensitiveData.rule.actionRequired',
                defaultMessage: '请选择命中动作',
              }),
            },
          ]}
        >
          <Select
            options={[
              {
                value: 'deny',
                label: intl.formatMessage({
                  id: 'pages.protection.sensitiveData.action.block',
                  defaultMessage: '阻断',
                }),
                disabled: effectiveMode === 'block' && Boolean(event) && !sync,
              },
              {
                value: 'redact',
                label: intl.formatMessage({
                  id: 'pages.protection.sensitiveData.action.redact',
                  defaultMessage: '改写',
                }),
                disabled:
                  effectiveMode === 'block' && Boolean(event) && !redactable,
              },
            ]}
          />
        </Form.Item>

        {action === 'redact' ? (
          <Form.Item
            name="replacement"
            label={intl.formatMessage({
              id: 'pages.protection.sensitiveData.rule.replacement',
              defaultMessage: '替换占位符',
            })}
            rules={[
              {
                required: true,
                message: intl.formatMessage({
                  id: 'pages.protection.sensitiveData.rule.replacementRequired',
                  defaultMessage: '改写必须提供占位符',
                }),
              },
            ]}
          >
            <Input placeholder="[已脱敏]" />
          </Form.Item>
        ) : null}
      </Form>

      {incompatible ? (
        <Alert
          type="warning"
          showIcon
          title={intl.formatMessage({
            id: 'pages.protection.sensitiveData.rule.incompatible',
            defaultMessage: '当前有效模式为拦截，该规则不满足执行条件',
          })}
          description={incompatibleReason ?? ''}
        />
      ) : null}

      <Typography.Paragraph
        type="secondary"
        style={{ marginTop: 12, marginBottom: 0 }}
      >
        {intl.formatMessage({
          id: 'pages.protection.sensitiveData.rule.footerNote',
          defaultMessage:
            '规则保存后进入草稿；发布后 AI Gateway 按发布模式执行。观察只记录 would_block / would_redact，不拦截或改写。',
        })}
      </Typography.Paragraph>
    </Drawer>
  );
}

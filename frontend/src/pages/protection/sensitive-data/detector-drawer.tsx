import { useIntl } from '@umijs/max';
import {
  Alert,
  Button,
  Descriptions,
  Drawer,
  Form,
  Input,
  Select,
  Space,
  Switch,
  Tag,
  Typography,
} from 'antd';
import { useEffect, useMemo, useState } from 'react';
import { validateSensitivePattern } from '@/services/ant-design-pro/api';
import type {
  SensitiveDetector,
  SensitiveRule,
} from '@/services/axivow/sensitive-protection';
import { groupTitleOf, ruleFieldLabel } from './catalog';

type Props = {
  open: boolean;
  initial: SensitiveDetector | null;
  referencingRules: SensitiveRule[];
  canDraft: boolean;
  onClose: () => void;
  onSave: (detector: SensitiveDetector) => void;
};

type FormValues = {
  category: string;
  name: string;
  description: string;
  pattern: string;
  validator: SensitiveDetector['validator'];
  sample: string;
  counter_example: string;
  enabled: boolean;
};

type TestResult = { ok: boolean; text: string };

function syntheticSample(category: string, pattern: string): string {
  if (pattern.includes('@')) return 'alice@example.com';
  if (category.includes('private_key')) {
    return '-----BEGIN PRIVATE KEY-----\nMIIBVAIBADANBgkq\n-----END PRIVATE KEY-----';
  }
  if (category.includes('aws_access_key')) return 'AKIAABCDEFGHIJKLMNOP';
  if (category.includes('phone')) return '13800138000';
  if (category.includes('credit_card')) return '4111 1111 1111 1111';
  if (category.includes('customer') || category.includes('employee')) {
    return 'EMP-2026-0001';
  }
  if (category.includes('api_key') || category.includes('token')) {
    return 'sk-ant-0123456789abcdef';
  }
  return '';
}

/**
 * 识别分类详情与编辑。内置分类可覆盖名称/说明/正则/校验器/启停，分类 ID
 * 不可修改；正则与样例以服务端 Go RE2 的实际匹配为准。
 */
export default function DetectorDrawer({
  open,
  initial,
  referencingRules,
  canDraft,
  onClose,
  onSave,
}: Props) {
  const intl = useIntl();
  const [form] = Form.useForm<FormValues>();
  const category = Form.useWatch('category', form);
  const [testing, setTesting] = useState(false);
  const [testResult, setTestResult] = useState<TestResult | null>(null);
  const [enabled, setEnabled] = useState(initial?.enabled ?? true);
  const editing = Boolean(initial);

  const defaultSample = useMemo(() => {
    if (!initial) return '';
    return (
      initial.sample || syntheticSample(initial.category, initial.pattern) || ''
    );
  }, [initial]);

  const defaultCounter = initial?.counter_example ?? '';

  useEffect(() => {
    if (!open) return;
    setTestResult(null);
    setEnabled(initial?.enabled ?? true);
    form.setFieldsValue({
      category: initial?.category ?? '',
      name: initial?.name ?? '',
      description: initial?.description ?? '',
      pattern: initial?.pattern ?? '',
      validator: initial?.validator ?? 'none',
      sample: defaultSample,
      counter_example: defaultCounter,
      enabled: initial?.enabled ?? true,
    });
  }, [open, initial, defaultSample, defaultCounter, form]);

  const runTest = async () => {
    let values: FormValues;
    try {
      values = await form.validateFields(['pattern']);
    } catch {
      return;
    }
    setTesting(true);
    try {
      const result = await validateSensitivePattern({
        pattern: values.pattern,
        sample: form.getFieldValue('sample') || '',
        counter_example: form.getFieldValue('counter_example') || '',
      });
      const parts: string[] = [
        intl.formatMessage({
          id: 'pages.protection.sensitiveData.detector.accepted',
          defaultMessage: '服务端已接受该正则',
        }),
      ];
      const sample = form.getFieldValue('sample') as string | undefined;
      const counter = form.getFieldValue('counter_example') as
        | string
        | undefined;
      if (sample) {
        parts.push(
          intl.formatMessage(
            result.sample_matches
              ? {
                  id: 'pages.protection.sensitiveData.detector.sampleMatched',
                  defaultMessage: '样例命中',
                }
              : {
                  id: 'pages.protection.sensitiveData.detector.sampleMissed',
                  defaultMessage: '样例未命中',
                },
          ),
        );
      }
      if (counter) {
        parts.push(
          intl.formatMessage(
            result.counter_matches
              ? {
                  id: 'pages.protection.sensitiveData.detector.counterMatched',
                  defaultMessage: '反例也命中（请调整）',
                }
              : {
                  id: 'pages.protection.sensitiveData.detector.counterMissed',
                  defaultMessage: '反例未命中',
                },
          ),
        );
      }
      const ok =
        (!sample || result.sample_matches) &&
        (!counter || !result.counter_matches);
      setTestResult({
        ok,
        text: parts.join(
          intl.formatMessage({
            id: 'pages.protection.sensitiveData.detector.resultSeparator',
            defaultMessage: '；',
          }),
        ),
      });
    } catch (err) {
      setTestResult({
        ok: false,
        text:
          err instanceof Error
            ? err.message
            : intl.formatMessage({
                id: 'pages.protection.sensitiveData.detector.testFailed',
                defaultMessage: '验证失败',
              }),
      });
    } finally {
      setTesting(false);
    }
  };

  const submit = async () => {
    const values = await form.validateFields();
    onSave({
      category: values.category.trim(),
      name: values.name.trim(),
      description: (values.description ?? '').trim(),
      pattern: values.pattern,
      validator: values.validator ?? 'none',
      enabled: values.enabled,
      builtin: initial?.builtin ?? false,
      sample: values.sample ?? '',
      counter_example: values.counter_example ?? '',
    });
  };

  return (
    <Drawer
      open={open}
      title={
        editing
          ? intl.formatMessage(
              {
                id: 'pages.protection.sensitiveData.detector.editTitle',
                defaultMessage: '识别分类 · {name}',
              },
              { name: initial?.name || initial?.category },
            )
          : intl.formatMessage({
              id: 'pages.protection.sensitiveData.detector.createTitle',
              defaultMessage: '新增自定义识别分类',
            })
      }
      size={640}
      destroyOnHidden
      onClose={onClose}
      footer={
        canDraft ? (
          <Space>
            <Button onClick={runTest} loading={testing}>
              {intl.formatMessage({
                id: 'pages.protection.sensitiveData.detector.testMatch',
                defaultMessage: '测试匹配',
              })}
            </Button>
            <Button onClick={onClose}>
              {intl.formatMessage({
                id: 'pages.protection.sensitiveData.cancel',
                defaultMessage: '取消',
              })}
            </Button>
            <Button type="primary" onClick={submit}>
              {intl.formatMessage({
                id: 'pages.protection.sensitiveData.rule.saveToDraft',
                defaultMessage: '保存到草稿',
              })}
            </Button>
          </Space>
        ) : null
      }
    >
      {!canDraft ? (
        <Typography.Paragraph type="secondary">
          {intl.formatMessage({
            id: 'pages.protection.sensitiveData.detector.readonly',
            defaultMessage: '只读：缺少 policies:draft 权限',
          })}
        </Typography.Paragraph>
      ) : null}

      <Form form={form} layout="vertical" disabled={!canDraft}>
        <Form.Item
          name="category"
          label={intl.formatMessage({
            id: 'pages.protection.sensitiveData.detectors.categoryId',
            defaultMessage: '分类 ID',
          })}
          rules={[
            {
              required: true,
              message: intl.formatMessage({
                id: 'pages.protection.sensitiveData.detector.categoryRequired',
                defaultMessage: '请输入分类 ID',
              }),
            },
            {
              pattern: /^[a-z][a-z0-9_]*(\.[a-z0-9_]+)+$/,
              message: intl.formatMessage({
                id: 'pages.protection.sensitiveData.detector.categoryPattern',
                defaultMessage: '使用小写点分命名，例如 custom.employee_id',
              }),
            },
          ]}
          extra={
            editing
              ? intl.formatMessage({
                  id: 'pages.protection.sensitiveData.detector.categoryEditExtra',
                  defaultMessage:
                    '分类 ID 创建后不可修改；内置分类保存后成为覆盖版本。',
                })
              : intl.formatMessage({
                  id: 'pages.protection.sensitiveData.detector.categoryCreateExtra',
                  defaultMessage: '同一分类只能存在一条识别规则。',
                })
          }
        >
          <Input placeholder="custom.employee_id" disabled={editing} />
        </Form.Item>

        <Form.Item
          name="name"
          label={intl.formatMessage({
            id: 'pages.protection.sensitiveData.detectors.name',
            defaultMessage: '名称',
          })}
          rules={[
            {
              required: true,
              message: intl.formatMessage({
                id: 'pages.protection.sensitiveData.detector.nameRequired',
                defaultMessage: '请输入名称',
              }),
            },
          ]}
        >
          <Input
            placeholder={intl.formatMessage({
              id: 'pages.protection.sensitiveData.detector.namePlaceholder',
              defaultMessage: '员工号',
            })}
          />
        </Form.Item>

        <Form.Item
          name="description"
          label={intl.formatMessage({
            id: 'pages.protection.sensitiveData.detector.description',
            defaultMessage: '一句话说明',
          })}
        >
          <Input
            placeholder={intl.formatMessage({
              id: 'pages.protection.sensitiveData.detector.descriptionPlaceholder',
              defaultMessage: '列表与事件中展示的识别说明',
            })}
          />
        </Form.Item>

        <Form.Item
          name="pattern"
          label={intl.formatMessage({
            id: 'pages.protection.sensitiveData.detector.pattern',
            defaultMessage: '完整正则',
          })}
          rules={[
            {
              required: true,
              message: intl.formatMessage({
                id: 'pages.protection.sensitiveData.detector.patternRequired',
                defaultMessage: '请输入正则',
              }),
            },
          ]}
          extra={intl.formatMessage({
            id: 'pages.protection.sensitiveData.detector.patternExtra',
            defaultMessage:
              '使用 Go RE2 语法，由服务端编译校验；不支持环视与反向引用。',
          })}
        >
          <Input.TextArea
            autoSize={{ minRows: 3, maxRows: 6 }}
            style={{ fontFamily: 'monospace' }}
          />
        </Form.Item>

        <Space size="large" style={{ display: 'flex' }} align="start">
          <Form.Item
            name="validator"
            label={intl.formatMessage({
              id: 'pages.protection.sensitiveData.detector.validator',
              defaultMessage: '附加校验',
            })}
            style={{ flex: 1 }}
          >
            <Select
              options={[
                {
                  value: 'none',
                  label: intl.formatMessage({
                    id: 'pages.protection.sensitiveData.detector.validatorNone',
                    defaultMessage: '无',
                  }),
                },
                {
                  value: '',
                  label: intl.formatMessage({
                    id: 'pages.protection.sensitiveData.detector.validatorNoneEmpty',
                    defaultMessage: '无（空值）',
                  }),
                },
                {
                  value: 'luhn',
                  label: intl.formatMessage({
                    id: 'pages.protection.sensitiveData.detector.validatorLuhn',
                    defaultMessage: 'Luhn 校验（银行卡号）',
                  }),
                },
                {
                  value: 'phone_digits',
                  label: intl.formatMessage({
                    id: 'pages.protection.sensitiveData.detector.validatorPhone',
                    defaultMessage: '电话位数（8–15 位数字）',
                  }),
                },
              ]}
            />
          </Form.Item>
          <Form.Item
            name="enabled"
            label={intl.formatMessage({
              id: 'pages.protection.sensitiveData.detectors.enabled',
              defaultMessage: '参与匹配',
            })}
            valuePropName="checked"
            style={{ width: 120 }}
          >
            <Switch onChange={(checked) => setEnabled(checked)} />
          </Form.Item>
        </Space>

        <Space size="large" style={{ display: 'flex' }} align="start">
          <Form.Item
            name="sample"
            label={intl.formatMessage({
              id: 'pages.protection.sensitiveData.detector.sample',
              defaultMessage: '合成样例（应命中）',
            })}
            style={{ flex: 1 }}
          >
            <Input style={{ fontFamily: 'monospace' }} />
          </Form.Item>
          <Form.Item
            name="counter_example"
            label={intl.formatMessage({
              id: 'pages.protection.sensitiveData.detector.counterExample',
              defaultMessage: '反例（不应命中）',
            })}
            style={{ flex: 1 }}
          >
            <Input style={{ fontFamily: 'monospace' }} />
          </Form.Item>
        </Space>
      </Form>

      <Descriptions
        size="small"
        column={2}
        items={[
          {
            key: 'group',
            label: intl.formatMessage({
              id: 'pages.protection.sensitiveData.detectors.group',
              defaultMessage: '所属分组',
            }),
            children: groupTitleOf(initial?.category ?? category ?? ''),
          },
          {
            key: 'source',
            label: intl.formatMessage({
              id: 'pages.protection.sensitiveData.detectors.source',
              defaultMessage: '来源',
            }),
            children: intl.formatMessage(
              initial?.builtin
                ? {
                    id: 'pages.protection.sensitiveData.detectors.builtin',
                    defaultMessage: '内置',
                  }
                : {
                    id: 'pages.protection.sensitiveData.detectors.custom',
                    defaultMessage: '自定义',
                  },
            ),
          },
        ]}
        style={{ marginBottom: 12 }}
      />

      {testResult ? (
        <Alert
          type={testResult.ok ? 'success' : 'warning'}
          showIcon
          style={{ marginBottom: 12 }}
          title={testResult.text}
          description={
            <Typography.Text type="secondary">
              {intl.formatMessage({
                id: 'pages.protection.sensitiveData.detector.testNote',
                defaultMessage:
                  '样例由合成数据填充；服务端验证只证明当前样例，不代表真实场景全部通过。',
              })}
            </Typography.Text>
          }
        />
      ) : null}

      {referencingRules.length > 0 ? (
        <div style={{ marginTop: 12 }}>
          <Typography.Text strong>
            {intl.formatMessage(
              {
                id: 'pages.protection.sensitiveData.detector.referencedBy',
                defaultMessage: '被 {count} 条运行规则引用',
              },
              { count: referencingRules.length },
            )}
          </Typography.Text>
          <Space
            orientation="vertical"
            size={4}
            style={{ display: 'flex', marginTop: 4 }}
          >
            {referencingRules.map((rule) => (
              <span key={rule.id}>
                <Tag>{rule.id}</Tag>
                {rule.event} → {ruleFieldLabel(rule)} ·{' '}
                {rule.action === 'deny'
                  ? intl.formatMessage({
                      id: 'pages.protection.sensitiveData.action.block',
                      defaultMessage: '阻断',
                    })
                  : intl.formatMessage({
                      id: 'pages.protection.sensitiveData.action.redact',
                      defaultMessage: '改写',
                    })}
              </span>
            ))}
            {!enabled ? (
              <Typography.Text type="danger">
                {intl.formatMessage({
                  id: 'pages.protection.sensitiveData.detector.disabledWarning',
                  defaultMessage:
                    '停用后保存策略会被后端拒绝：必须同时删除这些运行规则。保存时会再次确认。',
                })}
              </Typography.Text>
            ) : null}
          </Space>
        </div>
      ) : null}
    </Drawer>
  );
}

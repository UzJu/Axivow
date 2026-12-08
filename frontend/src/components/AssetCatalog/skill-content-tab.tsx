import { ArrowLeftOutlined } from '@ant-design/icons';
import { useIntl } from '@umijs/max';
import { Button, Collapse, Empty, Select, Space, Tag, Typography } from 'antd';
import { useEffect, useState } from 'react';
import {
  AssetVersionPanel,
  type AssetVersionRow,
} from '@/components/AIInventory/asset-version';
import {
  SkillContentPanel,
  type SkillPreviewHighlight,
} from '@/components/AIInventory/skill-preview';
import { versionName } from '@/pages/skills/detail/presentation';

export type SkillFindingTarget = {
  contentHash?: string;
  file: string;
  line?: number | null;
  findingId?: string;
  /** The finding carried no content version; the preview uses a fallback. */
  missingVersion?: boolean;
} | null;

/**
 * Content tab: pick a Skill version, browse its archive and highlight the
 * finding's file/line. The report's version stays visible even when a different
 * version is being inspected.
 */
export function SkillContentTab({
  assetId,
  versions,
  currentHash,
  reportHash,
  target,
  onReturnToFinding,
}: {
  assetId: string;
  versions: AssetVersionRow[];
  /** Latest content version observed for the asset. */
  currentHash?: string;
  /** Version bound to the latest completed report, when known. */
  reportHash?: string;
  target: SkillFindingTarget;
  onReturnToFinding?: (findingId: string) => void;
}) {
  const intl = useIntl();
  const withContent = versions.filter((version) => version.content_hash);
  const defaultHash = currentHash ?? withContent[0]?.content_hash;
  const [selectedHash, setSelectedHash] = useState<string | undefined>(
    target?.contentHash ?? reportHash ?? defaultHash,
  );

  const targetKey = `${target?.findingId ?? ''}|${target?.contentHash ?? ''}|${
    target?.file ?? ''
  }|${target?.line ?? ''}|${reportHash ?? ''}|${defaultHash ?? ''}`;
  useEffect(() => {
    setSelectedHash(target?.contentHash ?? reportHash ?? defaultHash);
  }, [targetKey]);

  const highlight: SkillPreviewHighlight = target
    ? { file: target.file, line: target.line }
    : null;
  const mismatch =
    Boolean(target) &&
    Boolean(reportHash) &&
    Boolean(selectedHash) &&
    selectedHash !== reportHash;

  if (!withContent.length) {
    return (
      <Empty
        description={intl.formatMessage({
          id: 'component.assetCatalog.content.noVersions',
          defaultMessage:
            '该 Skill 没有已上传的内容版本；Agent 上传内容后即可在这里查看文件。',
        })}
      />
    );
  }

  return (
    <Space orientation="vertical" size="middle" style={{ width: '100%' }}>
      <Space wrap align="center">
        <Typography.Text type="secondary">
          {intl.formatMessage({
            id: 'component.assetCatalog.content.viewVersion',
            defaultMessage: '查看版本',
          })}
        </Typography.Text>
        <Select
          aria-label={intl.formatMessage({
            id: 'component.assetCatalog.content.selectVersionAria',
            defaultMessage: '选择 Skill 内容版本',
          })}
          value={selectedHash}
          onChange={setSelectedHash}
          style={{ minWidth: 260 }}
          options={withContent.map((version) => ({
            value: version.content_hash,
            label: `${versionName(version)}${
              version.content_available === false
                ? intl.formatMessage({
                    id: 'component.assetCatalog.content.unavailableSuffix',
                    defaultMessage: '（内容不可用）',
                  })
                : ''
            }`,
          }))}
        />
        {reportHash ? (
          <Tag color="blue">
            {intl.formatMessage(
              {
                id: 'component.assetCatalog.content.reportVersion',
                defaultMessage: '报告对应：{hash}',
              },
              { hash: shortHash(reportHash) },
            )}
          </Tag>
        ) : (
          <Tag>
            {intl.formatMessage({
              id: 'component.assetCatalog.content.noReportVersion',
              defaultMessage: '报告未关联内容版本',
            })}
          </Tag>
        )}
        {selectedHash === currentHash ? (
          <Tag>
            {intl.formatMessage({
              id: 'component.assetCatalog.content.currentVersion',
              defaultMessage: '当前版本',
            })}
          </Tag>
        ) : null}
        {target?.findingId && onReturnToFinding ? (
          <Button
            size="small"
            type="link"
            icon={<ArrowLeftOutlined />}
            onClick={() => onReturnToFinding(target.findingId as string)}
          >
            {intl.formatMessage(
              {
                id: 'component.assetCatalog.content.returnToFinding',
                defaultMessage: '返回发现 {location}',
              },
              {
                location: `${target.file}${target.line ? `:${target.line}` : ''}`,
              },
            )}
          </Button>
        ) : null}
      </Space>
      {target?.missingVersion ? (
        <Typography.Text type="warning">
          {intl.formatMessage({
            id: 'component.assetCatalog.content.missingVersion',
            defaultMessage:
              '该发现未关联内容版本，当前定位基于所选版本，可能无法对应到原文。',
          })}
        </Typography.Text>
      ) : null}
      {mismatch ? (
        <Typography.Text type="warning">
          {intl.formatMessage({
            id: 'component.assetCatalog.content.versionMismatch',
            defaultMessage:
              '当前查看版本与报告对应版本不同；风险结论只适用于报告对应版本。',
          })}
        </Typography.Text>
      ) : null}
      <SkillContentPanel
        assetId={assetId}
        contentHash={selectedHash}
        highlight={highlight}
        height="calc(100vh - 360px)"
      />
      <Collapse
        size="small"
        items={[
          {
            key: 'versions',
            label: intl.formatMessage(
              {
                id: 'component.assetCatalog.content.versionHistory',
                defaultMessage: '版本历史（{count}）',
              },
              { count: versions.length },
            ),
            children: (
              <AssetVersionPanel assetType="skill" versions={versions} />
            ),
          },
        ]}
      />
    </Space>
  );
}

function shortHash(value: string) {
  return value.length > 8 ? `${value.slice(0, 8)}…` : value;
}

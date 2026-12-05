import { createStyles } from 'antd-style';

export const useUsageStyles = createStyles(({ token, css }) => ({
  metricCard: css`
    height: 100%;
    .ant-statistic-title {
      font-size: 13px;
      color: ${token.colorTextSecondary};
    }
    .ant-statistic-content {
      font-size: 24px;
      line-height: 32px;
      font-variant-numeric: tabular-nums;
    }
  `,
  metricFoot: css`
    margin-top: 6px;
    color: ${token.colorTextTertiary};
    font-size: 12px;
    line-height: 18px;
  `,
  chartFoot: css`
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    flex-wrap: wrap;
    margin-top: 12px;
    font-size: 12px;
  `,
  subChartTitle: css`
    margin: 16px 0 4px;
    color: ${token.colorTextSecondary};
    font-size: 12px;
    font-weight: 600;
  `,
  chartBlock: css`
    display: flex;
    flex-direction: column;
  `,
  pieBlock: css`
    margin-bottom: 4px;
  `,
  subSectionTitle: css`
    margin: 20px 0 12px;
    color: ${token.colorTextSecondary};
    font-size: 13px;
    font-weight: 600;
  `,
  sectionNote: css`
    display: block;
    margin-top: 12px;
    font-size: 12px;
    line-height: 18px;
  `,
  modelTable: css`
    .ant-table-thead > tr > th,
    .ant-table-tbody > tr > td {
      padding-left: 8px;
      padding-right: 8px;
    }
    .ant-table-thead > tr > th:first-child,
    .ant-table-tbody > tr > td:first-child {
      padding-left: 0;
    }
    .ant-table-thead > tr > th:last-child,
    .ant-table-tbody > tr > td:last-child {
      padding-right: 0;
    }
  `,
  mono: css`
    font-family: ${token.fontFamilyCode};
    font-size: 12px;
  `,
  muted: css`
    font-size: 12px;
    color: ${token.colorTextTertiary};
  `,
  loading: css`
    padding: 48px 0;
    text-align: center;
  `,
}));

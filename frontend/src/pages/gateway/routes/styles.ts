import { createStyles } from 'antd-style';

export const useRoutesStyles = createStyles(({ token, css }) => ({
  page: css`
    display: flex;
    flex-direction: column;
    gap: 16px;
    width: 100%;
    margin: 0;

    .ant-table {
      font-size: 13px;
    }
    .ant-table-thead > tr > th {
      background: ${token.colorFillQuaternary};
      color: ${token.colorTextSecondary};
      font-size: 12px;
      font-weight: 600;
    }
    .ant-table-tbody > tr > td {
      padding: 12px 16px;
      font-size: 13px;
    }
    .ant-tag {
      font-size: 12px;
      line-height: 20px;
    }
  `,
  tabBody: css`
    display: flex;
    flex-direction: column;
    gap: 8px;
  `,
  toolbar: css`
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
  `,
  table: css`
    .ant-pro-card {
      border-radius: ${token.borderRadiusLG}px;
    }
  `,
  tableNote: css`
    color: ${token.colorTextTertiary};
    font-size: 12px;
    line-height: 20px;
  `,
  drawerFooter: css`
    display: flex;
    align-items: center;
    justify-content: space-between;
    gap: 12px;
    flex-wrap: wrap;
  `,
  radioGroup: css`
    display: flex;
    flex-direction: column;
    gap: 10px;
  `,
  radioOption: css`
    display: flex;
    align-items: flex-start;
    margin-inline-end: 0;

    & .ant-radio {
      margin-top: 2px;
    }
  `,
  radioTitle: css`
    display: block;
    font-weight: 500;
  `,
  radioHint: css`
    display: block;
    color: ${token.colorTextTertiary};
    font-size: 12px;
    line-height: 18px;
  `,
  matchCell: css`
    display: flex;
    flex-direction: column;
    gap: 2px;
    min-width: 0;
  `,
  matchLine: css`
    display: flex;
    align-items: center;
    gap: 6px;
    min-width: 0;
  `,
  matchLabel: css`
    flex: none;
    width: 32px;
    color: ${token.colorTextTertiary};
    font-size: 11px;
    text-transform: uppercase;
  `,
  matchValue: css`
    font-size: 12.5px;
    word-break: break-all;
  `,
  upstreamCell: css`
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    min-width: 0;
  `,
  upstreamLink: css`
    height: auto;
    padding: 0;
    font-size: 13px;
    font-weight: 600;
    line-height: 20px;
  `,
  upstreamUrl: css`
    font-size: 12px;
    line-height: 18px;
    word-break: break-all;
  `,
  upstreamHint: css`
    color: ${token.colorTextTertiary};
    font-size: 11px;
    line-height: 16px;
  `,
  authCell: css`
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    gap: 2px;
  `,
  cellHint: css`
    color: ${token.colorTextTertiary};
    font-size: 11.5px;
    line-height: 16px;
  `,
  breakAll: css`
    font-size: 12.5px;
    word-break: break-all;
  `,
  providerNameCell: css`
    display: flex;
    flex-direction: column;
    gap: 2px;
  `,
  publishEntry: css`
    display: flex;
    flex-direction: column;
    font-size: 12.5px;
    line-height: 20px;
  `,
  publishNotes: css`
    display: flex;
    flex-direction: column;
    gap: 4px;
    margin-top: 10px;
  `,
  detailNote: css`
    font-size: 12px;
    line-height: 20px;
  `,
}));

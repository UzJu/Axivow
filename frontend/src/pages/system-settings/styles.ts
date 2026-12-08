import { createStyles } from 'antd-style';

export const useSettingsStyles = createStyles(({ token, css }) => ({
  page: css`
    display: flex;
    flex-direction: column;
    gap: 16px;
  `,
  tabBody: css`
    display: flex;
    flex-direction: column;
    gap: 12px;
  `,
  toolbar: css`
    display: flex;
    align-items: flex-start;
    justify-content: space-between;
    gap: 12px;
    flex-wrap: wrap;
  `,
  toolbarText: css`
    display: flex;
    flex-direction: column;
    gap: 2px;
    min-width: 0;
  `,
  defaultLine: css`
    display: flex;
    align-items: center;
    gap: 6px;
    flex-wrap: wrap;
    font-size: 13px;
    line-height: 22px;
  `,
  scopeLine: css`
    display: flex;
    align-items: center;
    gap: 6px;
    color: ${token.colorTextTertiary};
    font-size: 12px;
    line-height: 20px;
  `,
  toolbarActions: css`
    display: flex;
    align-items: center;
    gap: 8px;
    flex-wrap: wrap;
  `,
  filterTag: css`
    margin-inline-end: 0;
  `,
  tableWrap: css`
    overflow: hidden;
    background: ${token.colorBgContainer};
    border: 1px solid ${token.colorBorderSecondary};
    border-radius: ${token.borderRadiusLG}px;

    .ant-table {
      font-size: 13px;
    }
    .ant-table-thead > tr > th {
      background: ${token.colorFillQuaternary};
      color: ${token.colorTextSecondary};
      font-size: 12px;
      font-weight: 600;
      white-space: nowrap;
    }
    .ant-table-tbody > tr > td {
      padding: 12px 16px;
    }
    .ant-tag {
      font-size: 12px;
      line-height: 20px;
    }
  `,
  drawerTable: css`
    .ant-table {
      font-size: 13px;
    }
    .ant-table-thead > tr > th {
      white-space: nowrap;
      background: ${token.colorFillQuaternary};
      color: ${token.colorTextSecondary};
      font-size: 12px;
      font-weight: 600;
    }
    .ant-table-tbody > tr > td {
      padding: 10px 12px;
    }
    .ant-tag {
      font-size: 12px;
      line-height: 20px;
      white-space: nowrap;
    }
  `,
  rowHighlight: css`
    && > td {
      background: ${token.colorPrimaryBg};
      transition: background 0.4s ease;
    }
  `,
  modelCell: css`
    display: flex;
    flex-direction: column;
    gap: 2px;
    min-width: 0;
  `,
  modelTitle: css`
    display: flex;
    align-items: center;
    gap: 6px;
    flex-wrap: wrap;
  `,
  mono: css`
    max-width: 100%;
    overflow: hidden;
    color: ${token.colorTextSecondary};
    font-family: ui-monospace, SFMono-Regular, 'SF Mono', Menlo, monospace;
    font-size: 12px;
    white-space: nowrap;
    text-overflow: ellipsis;
  `,
  testCell: css`
    display: flex;
    flex-direction: column;
    gap: 2px;
    min-width: 0;
  `,
  testMeta: css`
    color: ${token.colorTextTertiary};
    font-size: 12px;
  `,
  drawerNote: css`
    display: block;
    margin-bottom: 12px;
    color: ${token.colorTextTertiary};
    font-size: 12px;
    line-height: 20px;
  `,
  drawerFooter: css`
    display: flex;
    align-items: center;
    justify-content: flex-end;
    gap: 8px;
  `,
  connectionPanel: css`
    display: flex;
    flex-direction: column;
    gap: 4px;
  `,
  formError: css`
    display: block;
    margin-top: 8px;
    color: ${token.colorError};
    font-size: 13px;
  `,
  modalBody: css`
    display: flex;
    flex-direction: column;
    gap: 8px;
  `,
  modalMeta: css`
    color: ${token.colorTextSecondary};
    font-size: 13px;
  `,
  modalHint: css`
    color: ${token.colorTextTertiary};
    font-size: 12px;
    line-height: 20px;
  `,
  inlineNote: css`
    display: block;
    color: ${token.colorTextTertiary};
    font-size: 12px;
    line-height: 20px;
  `,
}));

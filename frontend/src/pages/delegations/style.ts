import { createStyles } from 'antd-style';

export const useStyles = createStyles(({ token, css }) => ({
  toolbar: css`
    display: flex;
    align-items: center;
    gap: 12px;
    flex-wrap: wrap;
  `,
  toolbarMeta: css`
    margin-left: auto;
    font-size: 12px;
    color: ${token.colorTextTertiary};
    font-variant-numeric: tabular-nums;
    white-space: nowrap;
  `,
  route: css`
    display: flex;
    align-items: center;
    gap: 6px;
    min-width: 0;
  `,
  arrow: css`
    color: ${token.colorTextQuaternary};
    flex: none;
  `,
  mono: css`
    font-family: ${token.fontFamilyCode};
    font-size: 12px;
  `,
  truncate: css`
    display: block;
    overflow: hidden;
    white-space: nowrap;
    text-overflow: ellipsis;
  `,
  tags: css`
    display: flex;
    flex-wrap: wrap;
    gap: 4px;
  `,
  expiryCell: css`
    display: flex;
    flex-direction: column;
    align-items: flex-start;
    gap: 2px;
  `,
  expiryNote: css`
    font-size: 12px;
    color: ${token.colorTextTertiary};
    white-space: nowrap;
  `,
  drawerFooter: css`
    display: flex;
    justify-content: flex-end;
    gap: 8px;
  `,
  formAlert: css`
    margin-bottom: 16px;
  `,
}));

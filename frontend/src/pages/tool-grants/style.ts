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
  principal: css`
    display: flex;
    align-items: center;
    gap: 6px;
    min-width: 0;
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
  drawerFooter: css`
    display: flex;
    justify-content: flex-end;
    gap: 8px;
  `,
  formAlert: css`
    margin-bottom: 16px;
  `,
}));

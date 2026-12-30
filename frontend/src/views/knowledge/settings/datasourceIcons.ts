import feishuIcon from '@/assets/img/datasource-feishu.ico'
import gitlabIcon from '@/assets/img/datasource-gitlab.png'
import larkIcon from '@/assets/img/datasource-lark.svg'
import notionIcon from '@/assets/img/datasource-notion.ico'
import yuqueIcon from '@/assets/img/datasource-yuque.ico'
import rssIcon from '@/assets/img/datasource-rss.svg'
import confluenceIcon from '@/assets/img/datasource-confluence.svg'
import wecomIcon from '@/assets/img/im/wecom.svg'
import dingtalkIcon from '@/assets/img/im/dingtalk.svg'
import imaIcon from '@/assets/img/datasource-ima.png'
import seafileIcon from '@/assets/img/datasource-seafile.png'
import nextcloudIcon from '@/assets/img/datasource-nextcloud.svg'
import sharepointIcon from '@/assets/img/datasource-sharepoint.svg'

export const datasourceIconMap: Record<string, string> = {
  feishu: feishuIcon,
  lark: larkIcon,
  // Drive (云盘) connectors reuse the wiki icons - same product, same brand.
  feishu_drive: feishuIcon,
  lark_drive: larkIcon,
  notion: notionIcon,
  yuque: yuqueIcon,
  dingtalk: dingtalkIcon,
  dingtalk_drive: dingtalkIcon,
  wecom_drive: wecomIcon,
  rss: rssIcon,
  confluence: confluenceIcon,
  gitlab: gitlabIcon,
  ima: imaIcon,
  seafile: seafileIcon,
  nextcloud: nextcloudIcon,
  sharepoint: sharepointIcon,
}

export function getDatasourceIconUrl(type: string): string | undefined {
  return datasourceIconMap[type]
}

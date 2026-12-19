import unittest
from docreader.parser.mhtml_parser import MHTMLParser


class HTMLRemoteURLSpacesTests(unittest.TestCase):
    def test_remote_image_filename_spaces_are_encoded(self):
        content = MHTMLParser().html_to_markdown(
            '<p><img src="https://docs.example.test/Deployment Diagram.png?version=2" alt="Deployment"></p>')
        self.assertIn('![Deployment](https://docs.example.test/Deployment%20Diagram.png?version=2)', content)

    def test_remote_download_filename_spaces_are_encoded(self):
        content = MHTMLParser().html_to_markdown(
            '<a href="https://docs.example.test/Recovery Guide.pdf">Recovery guide</a>')
        self.assertIn('[Recovery guide](https://docs.example.test/Recovery%20Guide.pdf)', content)

    def test_existing_escapes_and_archived_image_keys_are_preserved(self):
        content = MHTMLParser().html_to_markdown(
            '<p><img src="https://docs.example.test/chart%20v2.png" alt="remote">'
            '<img src="images/local diagram.png" alt="local"></p>')
        self.assertIn('https://docs.example.test/chart%20v2.png', content)
        self.assertNotIn('%2520', content)
        self.assertIn('images/local diagram.png', content)


if __name__ == '__main__':
    unittest.main()
